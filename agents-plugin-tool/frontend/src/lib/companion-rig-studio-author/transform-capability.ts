import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { bindGizmo } from "./gizmo.ts";
import type { GizmoSlot } from "./gizmo.ts";
import type { TransformCapability } from "./selection-controller.ts";
import { rotationCapability } from "./rotation-writeback.ts";

const READONLY: TransformCapability = Object.freeze({ translate: false, rotate: false,
  translateReason: "js.companion.rig_studio.strip.reason.clip_readonly",
  rotateReason: "js.companion.rig_studio.strip.reason.clip_readonly" });

export function cueTransformCapability(document: ClipV2Document, stepIndex: number, slot: GizmoSlot, readOnly: boolean): TransformCapability {
  if (readOnly) return READONLY;
  const binding = bindGizmo(document, stepIndex, slot);
  const rotation = rotationCapability(document, stepIndex, slot);
  return { translate: binding.mode !== "readonly", rotate: rotation.ok,
    ...(binding.mode === "readonly" ? { translateReason: binding.reason === "Anchor look and pole targets are read-only"
      ? "js.companion.rig_studio.strip.reason.anchor_readonly" : "js.companion.rig_studio.strip.reason.translate_readonly" } : {}),
    ...(!rotation.ok ? { rotateReason: rotation.reason } : {}) };
}
export function boneTransformCapability(bone: string, readOnly: boolean): TransformCapability {
  if (readOnly) return READONLY;
  return bone === "hips" ? { translate: true, rotate: true } : {
    translate: false, rotate: true, translateReason: "js.companion.rig_studio.strip.reason.fk_rotate_only" };
}
