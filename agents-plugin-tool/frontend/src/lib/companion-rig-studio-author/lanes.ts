import type { BlendInstance, CompiledClip, Cue, StepSource } from "../companion-clip-v2/compile.ts";
import type { ActiveNow } from "./active-now.ts";

export type LaneId = "pose" | "ik" | "look" | "head" | "face" | "voice" | "motion" | "props";
export const LANE_ORDER: readonly LaneId[] = Object.freeze(["pose", "ik", "look", "head", "face", "voice", "motion", "props"]);
export type LaneOpcode = Cue["kind"] | "blend" | "blend_off" | "mark";

export function laneOfCue(cue: Cue): LaneId {
  switch (cue.kind) {
    case "bone": return ["head", "neck", "leftEye", "rightEye"].includes(cue.name) ? "head" : "pose";
    case "ik": case "ik_off": return cue.effector === "head" ? "head" : "ik";
    case "look": return "look";
    case "expr": return "face";
    case "reflex": return cue.channel === "lipsync" ? "voice" : cue.channel === "spring" ? "motion" : "face";
    case "hips": return "motion";
    case "prop": return "props";
  }
}

export interface LaneDiamond {
  readonly lane: LaneId;
  readonly step: number;
  readonly atS: number;
  readonly durS: number;
  readonly opcodes: readonly LaneOpcode[];
  readonly locked: boolean;
  /** Any reactive or time-varying value program in the grouped entries. */
  readonly dynamic: boolean;
}
export interface LaneRow { readonly id: LaneId; readonly diamonds: readonly LaneDiamond[] }

export function stepSourceOf(entry: object): StepSource | undefined {
  return (entry as { readonly source?: StepSource }).source;
}

/** Only this entry's programs count; a held prior cue may have different dynamics. */
export function entryIsDynamic(entry: Cue | BlendInstance): boolean {
  function dynamic(value: unknown): boolean {
    if (!value || typeof value !== "object") return false;
    if ("dynamic" in value && value.dynamic === true || "timeVarying" in value && value.timeVarying === true) return true;
    return Object.entries(value).some(([key, child]) => key !== "prior" && key !== "source" && dynamic(child));
  }
  return dynamic(entry);
}

/** A replacement blend can also end an instance; its control is not a blend_off step. */
export function blendStopOpcode(clip: CompiledClip, stop: object): "blend" | "blend_off" {
  const source = stepSourceOf(stop);
  return source && clip.blends.some(blend => stepSourceOf(blend)?.step === source.step) ? "blend" : "blend_off";
}

export function projectLanes(clip: CompiledClip, isLocked: (atS: number) => boolean): readonly LaneRow[] {
  const rows = new Map(LANE_ORDER.map(id => [id, new Map<number, LaneDiamond>()]));
  function insert(lane: LaneId, entry: object, opcode: LaneOpcode, duration: number, dynamic = false): void {
    const source = stepSourceOf(entry);
    if (!source) return;
    const row = rows.get(lane)!;
    const prior = row.get(source.step);
    row.set(source.step, {
      lane, ...source, durS: Math.max(prior?.durS ?? 0, duration / 1000),
      opcodes: prior ? prior.opcodes.includes(opcode) ? prior.opcodes : [...prior.opcodes, opcode] : [opcode],
      locked: prior?.locked ?? isLocked(source.atS), dynamic: dynamic || (prior?.dynamic ?? false),
    });
  }
  for (const track of clip.tracks.values()) for (const cue of track) {
    insert(laneOfCue(cue), cue, cue.kind, cue.duration, entryIsDynamic(cue));
  }
  for (const blend of clip.blends) {
    insert("motion", blend, "blend", blend.duration, entryIsDynamic(blend));
    if (blend.stop) insert("motion", blend.stop, blendStopOpcode(clip, blend.stop), blend.stop.duration);
  }
  for (const mark of clip.marks) insert("props", mark, "mark", 0);
  return LANE_ORDER.map(id => ({ id, diamonds: [...rows.get(id)!.values()].sort((a, b) => a.atS - b.atS || a.step - b.step) }));
}

export function activeLaneIds(active: ActiveNow): ReadonlySet<LaneId> {
  return new Set(active.items.map(item => item.lane));
}
