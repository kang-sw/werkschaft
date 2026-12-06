import type { BaselineSource } from "./fk-baseline.ts";
import type { FrameSource } from "../companion-clip-v2/playback.ts";
import type { CaptureInputs, IKTarget } from "../companion-clip-v2/track.ts";
import { sampleTrack } from "../companion-clip-v2/track.ts";
import type { ValueInputs } from "../companion-clip-v2/value.ts";
import type { IKOwner, OwnIKSource } from "./ik-ownership.ts";
import { interpretClipStep } from "../companion-clip-v2/validate.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { bindGizmo } from "./gizmo.ts";
import type { GizmoTransform } from "./gizmo.ts";
import { IDENTITY } from "../companion-clip-v2/math.ts";
import type { PointBasis } from "./ik-commit.ts";

export interface LimbContext {
  readonly baseline: BaselineSource;
  readonly host: ValueInputs & CaptureInputs;
  readonly sources: readonly FrameSource[];
  readonly own: OwnIKSource;
}
export function ownerSample(context: LimbContext, owner: IKOwner): IKTarget | undefined {
  let ordinal = -1;
  for (let i = 0; i <= owner.stepIndex; i++) {
    const step = interpretClipStep(context.own.document.steps[i]);
    if (step && (step.op === "ik" || step.op === "ik_off") && step.args[0] === owner.identity.target) ordinal++;
  }
  const cue = context.own.clip.tracks.get("ik:" + owner.identity.target)?.[ordinal];
  const track = context.own.source.tracks.find(track => track.cue === cue);
  if (!track) return;
  const channel = sampleTrack({ ...track, memory: { ...track.memory } }, context.host, owner.effector, context.own.source.mirror);
  return channel?.kind === "ik" ? channel : undefined;
}
export function resolvedPointBasis(context: LimbContext, preferred = "hips"): PointBasis | undefined {
  const anchor = context.host.anchor(preferred) ?? context.host.anchor("hips");
  if (!anchor) return;
  return { anchor: context.host.anchor(preferred) ? preferred : "hips", position: anchor.position,
    rotation: anchor.relativeRotation ?? anchor.rotation, scale: anchor.relativeScale ?? 1 };
}
/** Resolve each authored Point's own basis at gesture start, including socket/relative scale. */
export function pointTransform(context: LimbContext, point: unknown): GizmoTransform | undefined {
  const doc = { schema: "ws-companion-clip/v2", key: "basis", dur: 1,
    steps: [["ik", "hand_l", point]] } as ClipV2Document;
  const binding = bindGizmo(doc, 0);
  if (binding.basis.kind === "world") return { rotation: IDENTITY };
  const anchor = context.host.anchor(binding.basis.anchor ?? "hips");
  return anchor && { rotation: binding.basis.kind === "relative" ? anchor.relativeRotation ?? anchor.rotation : anchor.rotation,
    scale: binding.basis.kind === "relative" ? anchor.relativeScale ?? 1 : 1 };
}
