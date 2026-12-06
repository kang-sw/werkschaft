import type { AuthorGizmoView, StageGizmoPick, StudioBridge } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { SelectionController, StudioSelection } from "./selection-controller.ts";
import { bindGizmo, cueIdentityOf } from "./gizmo.ts";
import type { CueIdentity, GizmoSlot } from "./gizmo.ts";
import { syncInspectorSelection } from "./inspector.ts";
import { stepOptions } from "./ast.ts";
import { groupTimeline, selectTimelineGroup } from "./timeline.ts";
import { boneTransformCapability, cueTransformCapability } from "./transform-capability.ts";
import { mountContextStrip } from "./context-strip.ts";

interface SelectionSyncOptions {
  document(): ClipV2Document | null;
  readOnly(): boolean;
  /** Workspace pose refresh, used by the contextual strip after slot/mode changes. */
  repose?(): void;
}

/** Classic mode is a display projection, including the calibration drawer's prop value. */
export function selectionMode(selection: StudioSelection): string {
  if (selection.kind === "calibration") return "prop";
  if (selection.kind !== "cue") return selection.kind;
  const opcode = selection.cueKey?.opcode;
  if (opcode === "ik") return selection.slot === "pole" ? "pole" : "ik";
  return opcode && ["bone", "look", "prop", "hips"].includes(opcode) ? opcode : "none";
}

/** Projects the workspace's controller onto stage adapters; it owns no selection state. */
export function createSelectionSync(S: StudioBridge, controller: SelectionController, options: SelectionSyncOptions) {
  const hint = S as StudioBridge & { updateHint?(): void };
  const project = () => {
    S.state.mode = selectionMode(controller.get()); hint.updateHint?.();
    syncInspectorSelection(S.ui.inspBody, controller.get());
  };
  controller.subscribe(project);
  project();
  const strip = typeof document === "undefined" ? null : mountContextStrip(controller, {
    time: () => S.state.playTime, repose: () => options.repose?.(),
    pole(selection) {
      const doc = options.document();
      const step = doc?.steps[selection.stepIndex];
      if (!doc || !step || !Object.hasOwn(stepOptions(step)?.value ?? {}, "pole")) return { available: false };
      const capability = cueTransformCapability(doc, selection.stepIndex, "pole", options.readOnly());
      return { available: true, ...(!capability.translate && capability.translateReason ? { reason: capability.translateReason } : {}) };
    },
  });

  // Existing FK selectors call selectAuthorBone then workspace.time(). Bring those
  // picks into the same controller before any automatic playhead selection.
  function syncBone(): void {
    if (S.state.drawerMode === "calibration" || !S.stage?.getSelectedAuthorBone) return;
    const bone = S.stage.getSelectedAuthorBone();
    if (bone) controller.selectBone(bone);
    else if (controller.get().kind === "bone") controller.clear(false);
  }
  function rebindPlayhead(): void {
    syncBone();
    const doc = options.document();
    const group = doc ? selectTimelineGroup(groupTimeline(doc), S.state.playTime) : undefined;
    const selection = controller.get();
    if (!(selection.kind === "cue" && group?.cues.some(cue => cue.stepIndex === selection.stepIndex))) {
      const step = group?.cues.find(cue => ["ik", "look", "hips", "prop"].includes(cue.opcode))?.stepIndex ?? -1;
      controller.autoSelectCue(doc ? cueIdentityOf(doc, step) : null, step);
    }
    strip?.sync(); // the playhead moved: refresh the New-key time without polling
  }
  function view(): AuthorGizmoView | undefined {
    const selection = controller.get();
    return selection.kind === "cue" ? { transformMode: selection.transformMode, space: selection.space,
      editable: selection.capability[selection.transformMode] } : undefined;
  }
  function pose(): void {
    if (S.state.drawerMode === "calibration") {
      controller.selectCalibration(); S.stage?.setAuthorGizmo(null); return;
    }
    rebindPlayhead();
    const doc = options.document(), readOnly = options.readOnly();
    const selection = controller.get();
    if (selection.kind === "cue" && doc && selection.stepIndex >= 0) {
      controller.setCapability(cueTransformCapability(doc, selection.stepIndex, selection.slot, readOnly));
      const binding = bindGizmo(doc, selection.stepIndex, selection.slot);
      S.stage?.setAuthorGizmo({ ...binding, ...(readOnly ? { mode: "readonly" as const } : {}) },
        doc.steps[selection.stepIndex], view());
    } else if (selection.kind === "bone" && selection.bone) {
      controller.setCapability(boneTransformCapability(selection.bone, readOnly));
      const { transformMode, space } = controller.get();
      S.stage?.setAuthorTransform?.(transformMode, space);
      S.stage?.setAuthorGizmo(null);
    } else S.stage?.setAuthorGizmo(null);
  }
  function selectCue(step: number, slot: GizmoSlot = "target"): void {
    const doc = options.document(), id = doc ? cueIdentityOf(doc, step, slot) : null;
    if (!id) return;
    S.stage?.selectAuthorBone?.(null);
    controller.selectCue(id, step, slot);
  }
  function rebindCue(step: number, slot?: GizmoSlot, cueKey?: CueIdentity): void {
    const doc = options.document(), id = doc ? cueIdentityOf(doc, step, slot ?? controller.get().slot) : null;
    controller.rebind(step, slot, cueKey ?? id ?? undefined);
  }
  function selectBone(bone: string): void {
    S.stage?.selectAuthorBone?.(bone);
    controller.selectBone(bone);
  }
  function pick(pick: StageGizmoPick): void {
    if (pick.kind === "cue") controller.setSlot(pick.slot);
    else selectBone(pick.bone);
  }
  function selectTarget(target: string): boolean {
    const doc = options.document();
    const group = doc ? selectTimelineGroup(groupTimeline(doc), S.state.playTime) : undefined;
    const cue = group?.cues.find(cue => cue.opcode === (target === "pole" ? "ik" : target) &&
      (target !== "pole" || Object.hasOwn(stepOptions(doc!.steps[cue.stepIndex]!)?.value ?? {}, "pole")));
    if (cue) { selectCue(cue.stepIndex, target === "pole" ? "pole" : "target"); return true; }
    S.stage?.selectAuthorBone?.(null);
    syncBone();
    return false;
  }
  function canDragCue(): boolean {
    const selection = controller.get();
    return selection.kind === "cue" && selection.stepIndex >= 0 && !options.readOnly() &&
      selection.capability[selection.transformMode];
  }
  return { pose, rebindPlayhead, syncBone, view, selectCue, selectBone, rebindCue, pick, selectTarget, canDragCue };
}
