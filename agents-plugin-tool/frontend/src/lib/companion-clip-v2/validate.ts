import { parseClipJSON } from "./validate-json.ts";
import { checkValue, type ValueType } from "./validate-value.ts";

const SCHEMA = "ws-companion-clip/v2";
const MAX_TIME_SECONDS = 600;

const maskNames = ["touched", "full", "upper", "arms", "head", "hands", "face"] as const;
type MaskName = typeof maskNames[number];

export interface ClipV2Document {
  schema: typeof SCHEMA;
  key: string;
  mask?: MaskName | string[];
  blend?: "override" | "add";
  dur?: number;
  fade?: [number, number | "hold"];
  loop?: boolean | [number, number];
  steps: unknown[][];
}

type JSONRecord = Record<string, unknown>;
type CueForm = readonly [min: number, max: number, options?: readonly string[]];

const headerFields = new Set(["schema", "key", "mask", "blend", "dur", "fade", "loop", "steps"]);
const bones = new Set([
  "hips", "spine", "chest", "upperChest", "neck", "head", "leftEye", "rightEye", "jaw",
  ...["left", "right"].flatMap((side) => [
    "UpperLeg", "LowerLeg", "Foot", "Toes", "Shoulder", "UpperArm", "LowerArm", "Hand",
    "ThumbMetacarpal", "ThumbProximal", "ThumbDistal",
    ...["Index", "Middle", "Ring", "Little"].flatMap((finger) =>
      ["Proximal", "Intermediate", "Distal"].map((segment) => finger + segment)),
  ].map((part) => side + part)),
]);
export function isHumanoidBone(name: string): boolean {
  return bones.has(name);
}

const cueForms = new Map<string, CueForm>([
  ["at", [1, 1]],
  ["mark", [1, 1]],
  ["bone", [4, 4, ["dur", "ease"]]],
  ["pose", [1, 1, ["dur", "ease"]]],
  ["hips", [1, 2, ["dur", "ease", "arc", "via", "offset"]]],
  ["ik", [2, 2, ["dur", "ease", "w", "rot", "rot_of", "aim", "pole", "twist_ref", "palm_index", "palm_little", "split", "tip", "solver", "avoid", "arc", "via", "offset"]]],
  ["ik_off", [1, 1, ["dur", "ease"]]],
  ["prop", [2, 2, ["show", "dur", "ease", "pos", "rot", "rot_of", "aim", "offset", "w", "arc", "via"]]],
  ["look", [1, 1, ["dur", "ease", "w"]]],
  ["expr", [2, 2, ["dur", "ease"]]],
  ["reflex", [2, 2, ["w"]]],
  ["blend", [1, 1, ["id", "mode", "side", "mirror", "w", "speed", "dur", "ease", "loop"]]],
  ["blend_off", [1, 1, ["id", "side", "dur", "ease"]]],
]);
const literalOptions = new Map<string, readonly string[]>([
  ["ease", ["linear", "ease_in", "ease_out", "ease_in_out", "ease_out_back", "spring", "step"]],
  ["tip", ["wrist", "index"]],
  ["solver", ["two_bone", "phone_tap", "desk_reach", "desk_lock"]],
  ["mode", ["override", "add"]],
  ["side", ["left", "right"]],
]);

// Explicit end assertions match Go's absolute end-of-text anchor.
const clipKey = /^[a-z][a-z0-9_]{0,31}(?![\s\S])/;
const stdRef = /^std:[a-z][a-z0-9_-]*\/[a-z][a-z0-9_-]*(?![\s\S])/;
const reservedKey = /^(?:con|prn|aux|nul|(?:com|lpt)[1-9])$/;

function validKey(key: unknown): boolean {
  return typeof key === "string" && clipKey.test(key) && !reservedKey.test(key);
}

function record(raw: unknown): raw is JSONRecord {
  return raw !== null && typeof raw === "object" && !Array.isArray(raw);
}

function oneOf<T extends string>(raw: unknown, ...values: readonly T[]): raw is T {
  return values.some((value) => value === raw);
}

function nameOf(raw: unknown): raw is string {
  return typeof raw === "string" && raw.length > 0;
}

function isBone(raw: unknown): raw is string {
  return typeof raw === "string" && bones.has(raw);
}

function quote(raw: string): string {
  return JSON.stringify(raw);
}

function withContext<T>(context: string, read: () => T): T {
  try {
    return read();
  } catch (error) {
    if (!(error instanceof Error)) throw error;
    throw new Error(context + ": " + error.message);
  }
}

function millis(raw: unknown): number {
  if (typeof raw !== "number" || !Number.isFinite(raw) || raw < 0 || raw > MAX_TIME_SECONDS) {
    throw new Error("expected a literal time between 0 and 600 seconds");
  }
  const ms = raw * 1000;
  const rounded = Math.round(ms);
  if (Math.abs(ms - rounded) > 1e-6) throw new Error("sub-millisecond time is not supported");
  return rounded;
}

function loopBounds(raw: unknown): [number, number] {
  if (!Array.isArray(raw) || raw.length !== 2) throw new Error("loop must be a boolean or a two-element array");
  const start = withContext("loop start", () => millis(raw[0]));
  const end = withContext("loop end", () => millis(raw[1]));
  if (start >= end) throw new Error("loop start must precede loop end");
  return [start, end];
}

type Warn = (message: string) => void;
const quiet: Warn = () => {};

// Interpret only supported names, leaving the raw document authoritative.
export function clipMask(raw: unknown, warn: Warn = quiet): MaskName | string[] {
  if (raw === undefined) return "touched";
  if (typeof raw === "string") {
    if (oneOf(raw, ...maskNames)) return raw;
    warn("unknown mask " + quote(raw) + "; using an empty mask");
    return [];
  }
  if (!Array.isArray(raw)) throw new Error("invalid mask");
  return raw.filter((item): item is string => {
    if (typeof item !== "string") throw new Error("unknown mask member");
    if (isBone(item) || oneOf(item, "hips", "ik", "prop", "look", "expr", "reflex", "face", "upper", "arms", "hands")) return true;
    warn("unknown mask member " + quote(item) + "; ignored");
    return false;
  });
}

export function anchorOwner(anchor: string): string {
  const id = anchor.split("#", 1)[0]!;
  const alias = /^(?:palm|hand|shoulder)_([lr])$/.exec(id);
  if (alias) return `ik:hand_${alias[1]}`;
  const arm = isHumanoidBone(id) && /^(left|right)(?:Shoulder|UpperArm|LowerArm|Hand|Thumb|Index|Middle|Ring|Little)/.exec(id);
  if (arm) return arm[1] === "left" ? "ik:hand_l" : "ik:hand_r";
  return id === "head" || id === "neck" ? "ik:head" : `prop:${id}`;
}

function unknownOperand(op: string, args: unknown[]): string | undefined {
  const [first, second] = args;
  if (op === "ik" || op === "ik_off") {
    if (typeof first !== "string") throw new Error("IK effector must be a string");
    if (oneOf(first, "foot_l", "foot_r")) return "effector " + quote(first) + " is reserved";
    if (!oneOf(first, "hand_l", "hand_r", "head")) return "unknown IK effector " + quote(first);
  } else if (op === "reflex") {
    if (typeof first !== "string") throw new Error("reflex channel must be a string");
    if (!oneOf(first, "blink", "saccade", "lipsync", "spring")) return "unknown reflex channel " + quote(first);
    if (typeof second !== "string") throw new Error("reflex state must be a string");
    if (!oneOf(second, "auto", "on", "off")) return "unknown reflex state " + quote(second);
  } else if (op === "prop") {
    if (!Array.isArray(second) || typeof second[0] !== "string") throw new Error("invalid prop placement");
    if (!oneOf(second[0], "attach", "world", "detach")) return "unknown prop placement " + quote(second[0]);
  }
  return undefined;
}

// Validator, cue compiler and direct-duration accounting share this boundary.
// Copies of operands/options are filtered; no decoded node is removed or rewritten.
export function interpretClipStep(raw: unknown, warn: Warn = quiet): {
  op: string; args: unknown[]; options: JSONRecord;
} | undefined {
  if (!Array.isArray(raw) || raw.length === 0) throw new Error("expected an opcode array");
  const [op, ...args] = raw as unknown[];
  if (typeof op !== "string") throw new Error("opcode must be a string");
  const form = cueForms.get(op);
  if (!form) {
    warn("unknown opcode " + quote(op) + "; step ignored");
    return undefined;
  }
  const [min, max, allowed] = form;
  const tail = args.at(-1);
  const source = allowed && args.length > min && record(tail) ? args.pop() as JSONRecord : undefined;
  if (args.length < min || args.length > max) throw new Error("invalid arity for " + op);
  const ignored = unknownOperand(op, args);
  if (ignored) {
    warn(ignored + "; step ignored");
    return undefined;
  }
  const options: JSONRecord = Object.create(null);
  for (const name of Object.keys(source ?? {}).sort()) {
    if (!allowed?.includes(name)) {
      warn("unknown option " + quote(name) + " for " + op + "; ignored");
      continue;
    }
    const value = source![name];
    const choices = literalOptions.get(name);
    if (choices && typeof value === "string" && !oneOf(value, ...choices)) {
      warn("option " + name + ": unknown literal " + quote(value) + "; using default");
      continue;
    }
    options[name] = value;
  }
  return { op, args, options };
}

function palmReferences(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const names = raw.flatMap(palmReferences);
  if (oneOf(raw[0], "pos_of", "uv_of", "rel", "local")) names.push(raw[1] as string);
  return names;
}

export function validateClipV2(raw: string, expectedKey?: string): { document: ClipV2Document; refs: string[]; warnings: string[] } {
  const object = parseClipJSON(raw);
  if (!record(object)) throw new Error("clip must be a JSON object");
  const check = new ClipCheck();
  check.header(object, expectedKey);
  if (!Array.isArray(object.steps)) throw new Error("steps must be an array");
  for (const [index, step] of object.steps.entries()) {
    withContext("steps[" + index + "]", () => check.step(step, "steps[" + index + "]: "));
  }
  check.finish();
  // Header and step checks establish this type without replacing any decoded nodes.
  return { document: object as unknown as ClipV2Document, refs: check.refs, warnings: check.warnings };
}

class ClipCheck {
  readonly refs: string[] = [];
  readonly warnings: string[] = [];
  private duration = 0;
  private loop?: [number, number];
  private additive = false;
  private time = 0;
  private hasTimedCue = false;
  private hasWaveform = false;
  private readonly bonesAtTime = new Set<string>();

  header(object: JSONRecord, expectedKey?: string): void {
    for (const field of Object.keys(object).sort()) {
      if (!headerFields.has(field)) this.warnings.push("unknown header field " + quote(field) + "; ignored");
    }
    const { schema, key, mask, blend, dur, fade, loop } = object;
    if (schema !== SCHEMA) throw new Error("schema must be " + SCHEMA);
    if (!validKey(key)) throw new Error("invalid clip key");
    if (expectedKey && key !== expectedKey) throw new Error("key must match the clip file name");
    if (mask !== undefined) clipMask(mask, warning => this.warnings.push(warning));
    if (blend !== undefined) {
      if (!oneOf(blend, "override", "add")) throw new Error("blend must be override or add");
      this.additive = blend === "add";
    }
    if (dur !== undefined) {
      this.duration = withContext("dur", () => millis(dur));
      if (this.duration === 0) throw new Error("dur must be positive");
    }
    if (fade !== undefined) {
      if (!Array.isArray(fade) || fade.length !== 2) throw new Error("fade must be a two-element array");
      withContext("fade in", () => millis(fade[0]));
      if (fade[1] !== "hold") withContext("fade out", () => millis(fade[1]));
    }
    if (loop === true) {
      if (this.duration === 0) throw new Error("loop true requires a positive dur");
      this.loop = [0, this.duration];
    } else if (loop !== false && loop !== undefined) {
      this.loop = loopBounds(loop);
    }
  }

  finish(): void {
    if (!this.loop && this.duration === 0 && !this.hasTimedCue && (this.hasWaveform || this.refs.length > 0)) {
      throw new Error("dur is required for zero-duration waveform or blend cues without a loop");
    }
  }

  step(raw: unknown, context: string): void {
    const step = interpretClipStep(raw, warning => this.warnings.push(context + warning));
    if (!step) return;
    const { op, args, options } = step;
    if (this.additive && oneOf(op, "ik", "prop", "look")) {
      throw new Error(op + " is forbidden with blend add");
    }
    this.operands(op, args);
    const duration = this.options(options);
    if (op === "ik") this.palm(args, options);
    const end = this.time + duration;
    if (end > MAX_TIME_SECONDS * 1000) throw new Error("cue end exceeds 600 seconds");
    if (this.loop && this.time >= this.loop[0] && this.time < this.loop[1] && end > this.loop[1]) {
      throw new Error("cue crosses loop end");
    }
    this.hasTimedCue ||= duration > 0;
  }

  private operands(op: string, args: unknown[]): void {
    const [first, second] = args;
    switch (op) {
      case "at": {
        const at = withContext("at", () => millis(first));
        if (at < this.time) throw new Error("at must be non-decreasing");
        if (at !== this.time) this.bonesAtTime.clear();
        this.time = at;
        break;
      }
      case "mark":
        if (!nameOf(first)) throw new Error("mark requires a non-empty name");
        break;
      case "bone":
        this.directBone(first);
        this.angles(args.slice(1));
        break;
      case "pose":
        if (!record(first)) throw new Error("pose requires a bone object");
        for (const bone of Object.keys(first).sort()) {
          this.directBone(bone);
          const angles = first[bone];
          if (!Array.isArray(angles) || angles.length !== 3) {
            throw new Error("pose bone " + quote(bone) + " requires three Scalar angles");
          }
          withContext("pose bone " + quote(bone), () => this.angles(angles));
        }
        break;
      case "hips":
        withContext("hips position", () => this.value(first, "Point", "Vec3"));
        if (args.length === 2) this.value(second, "Vec3");
        break;
      case "ik": case "ik_off":
        if (op === "ik") {
          if (Array.isArray(second) && second[0] === "pin") {
            if (second.length > 2) throw new Error("invalid arity for pin");
            if (second.length === 2 && !nameOf(second[1])) throw new Error("pin requires a non-empty anchor name");
          } else this.value(second, "Point");
        }
        break;
      case "prop":
        if (!nameOf(first)) throw new Error("prop requires a non-empty ID");
        this.placement(second);
        break;
      case "look":
        if (first === "camera") break;
        if (Array.isArray(first) && first[0] === "dir") {
          if (first.length !== 3) throw new Error("invalid arity for dir");
          this.angles(first.slice(1));
        } else {
          this.value(first, "Point");
        }
        break;
      case "expr":
        if (!nameOf(first)) throw new Error("expr requires a non-empty name");
        this.value(second, "Scalar");
        break;
      case "reflex":
        break;
      case "blend":
        if (typeof first !== "string" || (!validKey(first) && !stdRef.test(first))) {
          throw new Error("invalid blend reference");
        }
        this.refs.push(first);
        break;
      case "blend_off":
        if (!nameOf(first)) throw new Error("blend_off requires a non-empty handle or reference");
        break;
    }
  }

  private directBone(raw: unknown): void {
    if (!isBone(raw)) throw new Error("unknown humanoid bone");
    if (this.bonesAtTime.has(raw)) throw new Error("duplicate bone write " + quote(raw) + " at the same cue time");
    this.bonesAtTime.add(raw);
  }

  private angles(args: unknown[]): void {
    for (const [index, angle] of args.entries()) {
      withContext("angle " + (index + 1), () => this.value(angle, "Scalar"));
    }
  }

  private placement(raw: unknown): void {
    if (!Array.isArray(raw) || raw.length === 0) throw new Error("invalid prop placement");
    const kind = typeof raw[0] === "string" ? raw[0] : "";
    switch (kind) {
      case "attach":
        if (raw.length !== 2 || !nameOf(raw[1])) throw new Error("attach requires one literal socket");
        break;
      case "world":
        if (raw.length !== 2) throw new Error("world requires one Point");
        this.value(raw[1], "Point");
        break;
      case "detach":
        if (raw.length !== 1) throw new Error("detach takes no operands");
        break;
      default: throw new Error("unknown prop placement " + quote(kind));
    }
  }

  private palm(args: unknown[], options: JSONRecord): void {
    const index = Object.hasOwn(options, "palm_index");
    const little = Object.hasOwn(options, "palm_little");
    if (index !== little) throw new Error("palm_index and palm_little must appear together");
    if (!index) return;
    if (args[0] === "head") throw new Error("palm options require a hand effector");
    if (options.tip === "index") throw new Error('palm options require tip "wrist"');
    if (options.solver !== undefined && options.solver !== "two_bone") {
      throw new Error('palm options require solver "two_bone"');
    }
    if (Array.isArray(args[1]) && args[1][0] === "pin") throw new Error("palm options cannot use a pin target");
    for (const name of ["palm_index", "palm_little"]) {
      for (const anchor of palmReferences(options[name])) {
        if (anchorOwner(anchor) === "ik:" + args[0]) {
          throw new Error("palm option references its own IK owner: " + quote(anchor));
        }
      }
    }
  }

  private options(options: JSONRecord): number {
    const names = Object.keys(options).sort();
    for (const [a, b] of [["arc", "via"], ["rot_of", "aim"]] as const) {
      if (Object.hasOwn(options, a) && Object.hasOwn(options, b)) throw new Error(a + " and " + b + " are mutually exclusive");
    }
    if (Object.hasOwn(options, "side") && options.mirror === true) {
      throw new Error("side and mirror true are mutually exclusive");
    }

    let duration = 0;
    for (const name of names) {
      withContext("option " + name, () => {
        if (name === "dur") duration = millis(options[name]);
        else this.option(name, options[name]);
      });
    }
    return duration;
  }

  private option(name: string, value: unknown): void {
    switch (name) {
      case "w": case "split": return this.value(value, "Scalar");
      case "twist_ref": case "rot": case "arc": case "offset": case "pos": return this.value(value, "Vec3");
      case "aim": case "pole": case "via": case "palm_index": case "palm_little": return this.value(value, "Point");
      case "loop":
        if (typeof value !== "boolean") loopBounds(value);
        return;
      case "rot_of": case "id":
        if (nameOf(value)) return;
        break;
      case "show": case "avoid": case "mirror":
        if (typeof value === "boolean") return;
        break;
      case "speed":
        if (typeof value === "number" && value > 0) return;
        break;
      default: {
        const choices = literalOptions.get(name);
        if (choices && oneOf(value, ...choices)) return;
      }
    }
    throw new Error("invalid literal value");
  }

  private value(raw: unknown, ...types: ValueType[]): void {
    if (checkValue(raw, ...types)) this.hasWaveform = true;
  }
}
