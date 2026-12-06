import { latestAt, milliseconds } from "../companion-clip-v2/clock.ts";
import type { CompiledClip, Cue, Effector, StepSource } from "../companion-clip-v2/compile.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { HUMANOID_BONES } from "./bone-gizmo.ts";
import type { GizmoSlot } from "./gizmo.ts";
import { ikWeights, resolveIKOwner, routeIKGesture, suspendedBones } from "./ik-ownership.ts";
import type { IKOwnership } from "./ik-ownership.ts";
import type { LimbContext } from "./limb-context.ts";
import { blendStopOpcode, entryIsDynamic, laneOfCue, LANE_ORDER, stepSourceOf } from "./lanes.ts";
import type { LaneId, LaneOpcode } from "./lanes.ts";
import { boneTransformCapability, cueTransformCapability } from "./transform-capability.ts";

export type ActiveReason = "authored" | "inherited" | "interpolating" | "locked" | "read-only" | "blocked";
export type ActiveFocus = { readonly kind: "cue"; readonly step: number; readonly slot: GizmoSlot } |
  { readonly kind: "bone"; readonly bone: string };
export interface ActiveItem {
  readonly lane: LaneId;
  readonly opcode: LaneOpcode;
  readonly detail: string;
  readonly step: number;
  readonly atS: number;
  readonly reason: ActiveReason;
  readonly fraction?: number;
  /** Reactive or time-varying programs keep interpolating throughout the hold. */
  readonly dynamic: boolean;
  readonly blockedBy?: { readonly step: number; readonly atS: number; readonly effector: Effector };
  readonly focus?: ActiveFocus;
}
export type ActiveSummaryKind = "editable" | "held" | "locked" | "read-only" | "blocked" | "empty";
export interface ActiveSummary { readonly kind: ActiveSummaryKind; readonly item?: ActiveItem }
export type OwnedHandle = "hand_l" | "hand_r" | "head" | "look" | "hips";
export interface ActiveNow {
  readonly tS: number;
  readonly items: readonly ActiveItem[];
  readonly owners: readonly { readonly handle: OwnedHandle; readonly item: ActiveItem | null }[];
  readonly summary: ActiveSummary;
}
export interface ActiveNowInput {
  readonly clip: CompiledClip;
  readonly document: ClipV2Document;
  readonly tS: number;
  readonly readOnly: boolean;
  readonly isLocked: (atS: number) => boolean;
  readonly limb?: LimbContext;
}

function cueDetail(cue: Cue): string {
  switch (cue.kind) {
    case "bone": case "expr": case "prop": return cue.name;
    case "ik": case "ik_off": return cue.effector;
    case "reflex": return cue.channel;
    default: return "";
  }
}

export function cueFocus(cue: Cue, step: number): ActiveFocus | undefined {
  if (cue.kind === "bone") return HUMANOID_BONES.includes(cue.name) ? { kind: "bone", bone: cue.name } : undefined;
  if (cue.kind === "ik" || cue.kind === "look" || cue.kind === "hips" ||
      cue.kind === "prop" && cue.placement.kind !== "detach") {
    return { kind: "cue", step, slot: "target" };
  }
  return undefined;
}

function intrinsicallyReadOnly(cue: Cue, step: number, input: ActiveNowInput): boolean {
  const capability = cue.kind === "bone" ? boneTransformCapability(cue.name, input.readOnly)
    : ["ik", "look", "hips", "prop"].includes(cue.kind)
      ? cueTransformCapability(input.document, step, "target", input.readOnly) : undefined;
  return !!capability && !capability.translate && !capability.rotate;
}

function ownership(input: ActiveNowInput): Map<Effector, IKOwnership> {
  const result = new Map<Effector, IKOwnership>();
  if (input.limb) for (const effector of ["hand_r", "hand_l", "head"] as const) {
    const { sources, own, host } = input.limb;
    result.set(effector, resolveIKOwner(sources, own, effector, null, host));
  }
  return result;
}

function blocker(cue: Cue, source: StepSource, owners: ReadonlyMap<Effector, IKOwnership>,
  suspended: ReadonlySet<string>): ActiveItem["blockedBy"] {
  for (const [effector, resolved] of owners) {
    // Resolve only real own-root owners, so every blockedBy link names this document.
    const route = routeIKGesture(resolved, "ik-handle");
    if (route.kind !== "retarget") continue;
    const owner = route.owner;
    if (cue.kind === "bone" && suspended.has(cue.name) && resolved.suspendedBones.has(cue.name) ||
        cue.kind === "ik" && cue.effector === effector && owner.stepIndex !== source.step) {
      return { step: owner.stepIndex, atS: owner.identity.atS, effector };
    }
  }
  return undefined;
}

function summarize(items: readonly ActiveItem[]): ActiveSummary {
  const ik = items.filter(item => item.opcode === "ik" || item.opcode === "ik_off")
    .sort((a, b) => b.atS - a.atS || b.step - a.step);
  const editable = ik.find(item => item.reason === "authored" && item.opcode === "ik");
  if (editable) return { kind: "editable", item: editable };
  for (const reason of ["blocked", "read-only", "locked"] as const) {
    const item = ik.find(item => item.reason === reason);
    if (item) return { kind: reason, item };
  }
  return ik[0] ? { kind: "held", item: ik[0] } : { kind: "empty" };
}

/** Projects the selected root clip at a playhead time, without evaluating or changing its AST.
 * Studio's playhead is clip-local (including loop tails), rather than accumulated loop time. */
export function activeAt(input: ActiveNowInput): ActiveNow {
  const { clip, tS } = input, tick = milliseconds(tS);
  const items: ActiveItem[] = [];
  const owners = ownership(input);
  const suspended = input.limb ? suspendedBones(ikWeights(input.limb.sources, input.limb.host)) : new Set<string>();
  function insert(entry: { tick: number; duration?: number }, lane: LaneId, opcode: LaneOpcode, detail: string,
    dynamic: boolean, readOnly = false, focus?: ActiveFocus, blockedBy?: ActiveItem["blockedBy"]): void {
    const source = stepSourceOf(entry);
    if (!source) return;
    const duration = entry.duration ?? 0, elapsed = tick - entry.tick;
    const transitioning = elapsed > 0 && elapsed < duration;
    const reason: ActiveReason = blockedBy ? "blocked" : input.readOnly || readOnly ? "read-only"
      : input.isLocked(source.atS) ? "locked" : elapsed === 0 ? "authored"
      : transitioning || dynamic ? "interpolating" : "inherited";
    items.push({
      lane, opcode, detail, ...source, reason, dynamic,
      ...(reason === "interpolating" && transitioning ? { fraction: elapsed / duration } : {}),
      ...(focus ? { focus } : {}), ...(blockedBy ? { blockedBy } : {}),
    });
  }
  for (const track of clip.tracks.values()) {
    const cue = track[latestAt(track, tick, cue => cue.tick)];
    if (!cue || cue.kind === "ik_off" && tick >= cue.tick + cue.duration) continue;
    const source = stepSourceOf(cue);
    if (!source) continue;
    insert(cue, laneOfCue(cue), cue.kind, cueDetail(cue), entryIsDynamic(cue),
      intrinsicallyReadOnly(cue, source.step, input), cueFocus(cue, source.step),
      blocker(cue, source, owners, suspended));
  }
  for (const blend of clip.blends) {
    if (tick < blend.tick) continue;
    const stop = blend.stop;
    if (stop && tick >= stop.tick + stop.duration) continue;
    // Playback does not retire a child on its done flag: its held state lasts until the stop.
    const stopping = stop && tick >= stop.tick;
    insert(stopping ? stop : blend, "motion", stopping ? blendStopOpcode(clip, stop) : "blend",
      blend.ref, entryIsDynamic(blend));
  }
  for (const mark of clip.marks) if (mark.tick === tick) insert(mark, "props", "mark", mark.name, false);
  items.sort((a, b) => LANE_ORDER.indexOf(a.lane) - LANE_ORDER.indexOf(b.lane) || a.atS - b.atS || a.step - b.step);
  const handles: readonly OwnedHandle[] = ["hand_r", "hand_l", "head", "look", "hips"];
  return {
    tS, items,
    owners: handles.map(handle => ({ handle, item: items.find(item =>
      (item.opcode === "ik" || item.opcode === "ik_off") && item.detail === handle ||
      item.opcode === handle && (handle === "look" || handle === "hips")) ?? null })),
    summary: summarize(items),
  };
}
