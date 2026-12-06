import type { CueIdentity, GizmoSlot } from "./gizmo.ts";

/** Single source of truth for Rig Studio viewport selection (Inspector, viewport
 * gizmos, W/E toolbar, contextual strip, and hint all derive from this). Pure
 * state: no DOM, stage, or document access. */
export type SelectionKind = "cue" | "bone" | "calibration" | "none";
export type TransformMode = "translate" | "rotate";
export type TransformSpace = "local" | "world";
/** Sticky edit targeting. Only the [Key at Playhead] toggle changes it. */
export type EditTarget = "source" | "playhead";

export interface TransformCapability {
  readonly translate: boolean;
  readonly rotate: boolean;
  /** i18n key explaining why translate is unavailable. */
  readonly translateReason?: string;
  /** i18n key explaining why rotate is unavailable. */
  readonly rotateReason?: string;
}

export interface StudioSelection {
  readonly kind: SelectionKind;
  /** Stable cue identity when kind is "cue" (its slot mirrors `slot`); otherwise null. */
  readonly cueKey: CueIdentity | null;
  /** Current step index of `cueKey` in the live (draft overlay) document; -1 unless kind is "cue". */
  readonly stepIndex: number;
  /** IK slot; always "target" unless the selected ik cue's pole is active. */
  readonly slot: GizmoSlot;
  /** Humanoid bone name when kind is "bone"; otherwise null. */
  readonly bone: string | null;
  /** Effective mode, always one the capability allows when either is allowed. */
  readonly transformMode: TransformMode;
  readonly space: TransformSpace;
  /** Set by ESC / empty-click deselect; blocks autoSelectCue until an explicit select or reset. */
  readonly explicitNone: boolean;
  readonly editTarget: EditTarget;
  readonly capability: TransformCapability;
}

export interface SelectionController {
  get(): StudioSelection;
  /** Explicit cue selection; clears explicitNone. Slot becomes `slot` when given,
   * otherwise resets to "target" whenever the identity (atS, opcode, target) or kind changes. */
  selectCue(cueKey: CueIdentity, stepIndex: number, slot?: GizmoSlot): void;
  /** Automatic pick on pose()/seek. Returns false and changes nothing while explicitNone.
   * A null cueKey drops to none without setting explicitNone. Identity change resets slot. */
  autoSelectCue(cueKey: CueIdentity | null, stepIndex: number): boolean;
  /** The same cue moved to a new step index after a draft edit; keeps slot unless given. */
  rebind(stepIndex: number, slot?: GizmoSlot, cueKey?: CueIdentity): void;
  /** No-op unless kind is "cue". */
  setSlot(slot: GizmoSlot): void;
  /** Explicit FK bone selection; clears explicitNone. */
  selectBone(bone: string): void;
  /** Calibration drawer prop editing. */
  selectCalibration(): void;
  /** Drop to none. explicit (default true) sets explicitNone (ESC / empty click). */
  clear(explicit?: boolean): void;
  /** Clip switch: none with explicitNone false. Does not change editTarget, space, or preferred mode. */
  reset(): void;
  /** Re-clamps transformMode against the new capability. */
  setCapability(capability: TransformCapability): void;
  /** Records the user's preferred mode (sticky across selections) and returns the clamped effective mode. */
  setTransformMode(mode: TransformMode): TransformMode;
  setSpace(space: TransformSpace): void;
  setEditTarget(target: EditTarget): void;
  toggleEditTarget(): EditTarget;
  /** Called after every effective state change with frozen snapshots. */
  subscribe(listener: (next: StudioSelection, prev: StudioSelection) => void): () => void;
}

export const FULL_CAPABILITY: TransformCapability = Object.freeze({ translate: true, rotate: true });

/** Spine stub; the implementation leaf replaces this body. */
export function createSelectionController(): SelectionController {
  throw new Error("createSelectionController is not implemented yet");
}
