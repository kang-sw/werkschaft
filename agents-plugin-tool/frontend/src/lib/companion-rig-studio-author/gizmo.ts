import { applyRotationEdit } from "./rotation-writeback.ts";
import { IDENTITY, add, inverse, normalize, rotate, scale } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { compileValue } from "../companion-clip-v2/value.ts";
import { checkValue } from "../companion-clip-v2/validate-value.ts";
import { interpretClipStep, validateClipV2 } from "../companion-clip-v2/validate.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { nodeAt, replaceAt, replaceStep, stepOptions } from "./ast.ts";
import type { ASTPath } from "./ast.ts";

export type GizmoSlot = "target" | "pole";
export type GizmoBasis = Readonly<{ kind: "world" | "hips" | "anchor" | "socket" | "relative"; anchor?: string }>;
export interface GizmoBinding {
  readonly stepIndex: number;
  readonly slot: GizmoSlot;
  readonly mode: "offset" | "rel" | "vector" | "dir" | "readonly";
  readonly path: ASTPath;
  readonly basis: GizmoBasis;
  readonly reason?: string;
}
export interface GizmoTransform {
  /** Resolved basis in world space. For rel use relativeRotation ?? rotation. */
  readonly rotation: Quat;
  /** rel's relativeScale, default 1. Offset vectors are unscaled. */
  readonly scale?: number;
  /** Sampled world rotation of the cue's oriented frame at drag start
   * (prop transform.rotation / ik rotation, identity when absent). Required for rotation edits. */
  readonly orientation?: Quat;
}
export type GizmoEdit =
  | { readonly kind: "world-delta"; readonly delta: Vec3 }
  | { readonly kind: "direction"; readonly yaw: number; readonly pitch: number }
  /** Absolute desired world rotation of the cue's oriented frame (the rotate handle's quaternion). */
  | { readonly kind: "rotation"; readonly rotation: Quat };
export type GizmoResult =
  | { readonly ok: true; readonly document: ClipV2Document }
  | { readonly ok: false; readonly document: ClipV2Document; readonly error: string };
export interface GizmoDrag {
  readonly binding: GizmoBinding;
  /** Delta is cumulative from drag start, never the preceding frame. */
  preview(edit: GizmoEdit): GizmoResult;
  /** Run the whole-document validator before accepting a released drag. */
  finish(edit: GizmoEdit): GizmoResult;
}
export interface CueIdentity {
  readonly atS: number;
  readonly opcode: string;
  readonly target: string;
  readonly slot: GizmoSlot;
}

function stepAtTime(document: ClipV2Document, stepIndex: number): number {
  let atS = 0;
  for (let i = 0; i <= stepIndex && i < document.steps.length; i++) {
    const step = document.steps[i]!;
    if (step[0] === "at" && typeof step[1] === "number") atS = step[1];
  }
  return atS;
}

export function cueIdentityOf(document: ClipV2Document, stepIndex: number, slot: GizmoSlot = "target"): CueIdentity | null {
  const step = document.steps[stepIndex];
  if (!step || step[0] === "at" || step[0] === "mark") return null;
  return {
    atS: stepAtTime(document, stepIndex),
    opcode: String(step[0]),
    target: typeof step[1] === "string" ? step[1] : "",
    slot,
  };
}

/** Resolve a cue's current step index by timestamp + (opcode, target) when indices shift. */
export function rebindCueStep(document: ClipV2Document, identity: CueIdentity, preferredIndex?: number): number {
  const matches = (step: readonly unknown[]) =>
    String(step[0]) === identity.opcode && (typeof step[1] === "string" ? step[1] : "") === identity.target;
  if (preferredIndex !== undefined && preferredIndex >= 0 && preferredIndex < document.steps.length) {
    const preferred = document.steps[preferredIndex]!;
    if (matches(preferred) && Math.abs(stepAtTime(document, preferredIndex) - identity.atS) <= 1e-6) {
      return preferredIndex;
    }
  }
  let curAt = 0;
  for (let i = 0; i < document.steps.length; i++) {
    const step = document.steps[i]!;
    if (step[0] === "at" && typeof step[1] === "number") { curAt = step[1]; continue; }
    if (Math.abs(curAt - identity.atS) <= 1e-6 && matches(step)) return i;
  }
  return -1;
}

const EXPRESSION_OPS = new Set([
  "add", "sub", "mul", "lerp", "x", "y", "z", "abs", "min", "max", "clamp", "remap",
  "osc", "pulse", "noise", "sig", "clock",
]);
function hasAnchor(node: unknown): boolean {
  return Array.isArray(node) && (node[0] === "pos_of" || node[0] === "uv_of" || node.some(hasAnchor));
}
function hasExpression(node: unknown): boolean {
  return Array.isArray(node) && ((typeof node[0] === "string" && EXPRESSION_OPS.has(node[0])) || node.some(hasExpression));
}
function literalVector(node: unknown): node is number[] {
  return Array.isArray(node) && node.length === 3 && node.every(value => typeof value === "number" && Number.isFinite(value));
}
function literalRel(node: unknown): node is [string, string, number, number, number] {
  return Array.isArray(node) && node[0] === "rel" && node.length === 5 &&
    node.slice(2).every(value => typeof value === "number" && Number.isFinite(value));
}

/** Input is validated; nested anchor expressions count as anchored targets. */
export function bindGizmo(document: ClipV2Document, stepIndex: number, slot: GizmoSlot = "target"): GizmoBinding {
  const step = document.steps[stepIndex];
  if (!step) throw new Error("Unknown cue step");
  if (!interpretClipStep(step)) {
    return Object.freeze({ stepIndex, slot, mode: "readonly",
      path: Object.freeze(["steps", stepIndex]), basis: Object.freeze({ kind: "world" }),
      reason: "Cue has no directly editable target" });
  }
  const op = step[0];
  const options = stepOptions(step);
  let path: ASTPath = ["steps", stepIndex, op === "ik" || op === "prop" ? 2 : 1];
  let target = nodeAt(document, path);
  let basis: GizmoBasis = { kind: "world" };
  let reason = "Cue has no directly editable target";
  let mode: GizmoBinding["mode"] = "readonly";

  if (slot === "pole") {
    if (op === "ik" && options && Object.hasOwn(options.value, "pole")) {
      path = ["steps", stepIndex, options.index, "pole"];
      target = options.value.pole;
    } else target = undefined;
  } else if (op === "prop") {
    const placement = target as unknown[];
    if (placement[0] === "attach") {
      mode = "offset";
      basis = { kind: "socket", anchor: placement[1] as string };
    } else if (placement[0] === "world") {
      path = [...path, 1];
      target = placement[1];
    } else target = undefined;
  }

  const anchored = hasAnchor(target);
  if ((op === "look" || slot === "pole") && anchored) {
    reason = "Anchor look and pole targets are read-only";
  } else if (slot === "target" && ["ik", "hips", "prop"].includes(op as string) && anchored) {
    mode = "offset";
    if (op === "hips") basis = { kind: "hips", anchor: "hips" };
    else if (op === "ik") {
      // Same traversal/order as track.ts: target.anchors[0], including nested anchors.
      const first = compileValue(target).anchors[0];
      basis = first ? { kind: "anchor", anchor: first.name } : { kind: "world" };
    }
    // World prop offsets intentionally stay in world identity, regardless of target anchors.
  } else if (mode !== "offset") {
    if (literalRel(target) && ["ik", "hips", "prop", "look"].includes(op as string)) {
      mode = "rel";
      basis = { kind: "relative", anchor: target[1] };
    } else if (op === "look" && slot === "target" && Array.isArray(target) &&
        target[0] === "dir" && target.slice(1).length === 2 &&
        target.slice(1).every(value => typeof value === "number" && Number.isFinite(value))) {
      mode = "dir";
    } else if (op === "hips" && slot === "target" && literalVector(target)) mode = "vector";
    else if (hasExpression(target)) reason = "Target is driven by an expression";
  }
  if (mode === "offset") path = ["steps", stepIndex, options?.index ?? step.length, "offset"];
  return Object.freeze({ stepIndex, slot, mode, path: Object.freeze([...path]),
    basis: Object.freeze(basis), ...(mode === "readonly" ? { reason } : {}) });
}

// Preserve arbitrary offset expressions, coalescing an existing trailing literal add.
function shiftedOffset(base: unknown, delta: Vec3): unknown {
  if (base === undefined) return [...delta];
  if (literalVector(base)) return add(base as unknown as Vec3, delta);
  if (Array.isArray(base) && base[0] === "add" && base.length === 3 && literalVector(base[2])) {
    return ["add", base[1], add(base[2] as unknown as Vec3, delta)];
  }
  return ["add", base, [...delta]];
}

/** Keep this handle for the entire drag. Stage resolution is captured once at drag start. */
export function createGizmoDrag(document: ClipV2Document, stepIndex: number, slot: GizmoSlot = "target", transform?: GizmoTransform): GizmoDrag {
  const binding = bindGizmo(document, stepIndex, slot);
  const step = document.steps[stepIndex]!;
  const options = stepOptions(step);
  const baseOffset = options?.value.offset;
  const baseTarget = binding.mode === "offset" ? undefined : nodeAt(document, binding.path);
  let rotation: Quat = IDENTITY;
  let relativeScale = 1;
  let transformError: string | undefined;
  if (binding.mode !== "readonly" && binding.mode !== "dir" && binding.basis.kind !== "world") {
    if (!transform || transform.rotation.length !== 4 || !transform.rotation.every(Number.isFinite) ||
        Math.hypot(...transform.rotation) < 1e-12) transformError = "Resolved gizmo basis rotation is required";
    else rotation = normalize(transform.rotation);
    if (binding.mode === "rel") {
      relativeScale = transform?.scale ?? 1;
      if (!Number.isFinite(relativeScale) || relativeScale <= 0) transformError = "Relative scale must be finite and positive";
    }
  }

  function apply(edit: GizmoEdit): ClipV2Document {
    if (edit.kind === "rotation") return applyRotationEdit(document, stepIndex, slot, transform?.orientation as Quat, edit.rotation);
    if (binding.mode === "readonly") throw new Error(binding.reason);
    if (transformError) throw new Error(transformError);
    if (binding.mode === "dir") {
      if (edit.kind !== "direction" || !Number.isFinite(edit.yaw) || !Number.isFinite(edit.pitch)) {
        throw new Error("Direction gizmo requires finite absolute yaw and pitch");
      }
      return replaceAt(document, binding.path, ["dir", edit.yaw, edit.pitch]);
    }
    if (edit.kind !== "world-delta" || edit.delta.length !== 3 || !edit.delta.every(Number.isFinite)) {
      throw new Error("Gizmo delta must be a finite world vector");
    }
    if (edit.delta.every(value => value === 0)) return document;
    const delta = scale(rotate(edit.delta, inverse(rotation)), 1 / relativeScale);
    if (!delta.every(Number.isFinite)) throw new Error("Converted gizmo delta must be finite");
    if (binding.mode === "offset") {
      const next = step.slice();
      const value = shiftedOffset(baseOffset, delta);
      checkValue(value, "Vec3");
      if (options) next[options.index] = { ...options.value, offset: value };
      else next.push({ offset: value });
      return replaceStep(document, stepIndex, next);
    }
    const target = baseTarget as number[] | [string, string, number, number, number];
    const translated = binding.mode === "rel"
      ? add(target.slice(2) as unknown as Vec3, delta)
      : add(target as unknown as Vec3, delta);
    if (!translated.every(Number.isFinite)) throw new Error("Translated gizmo coordinates must be finite");
    return replaceAt(document, binding.path, binding.mode === "rel" ? [target[0], target[1], ...translated] : translated);
  }

  function result(edit: GizmoEdit, finish: boolean): GizmoResult {
    try {
      const next = apply(edit);
      // Finish also checks envelope byte/depth limits and cue constraints.
      if (finish) validateClipV2(JSON.stringify(next), document.key);
      return { ok: true, document: next };
    } catch (error) {
      return { ok: false, document, error: error instanceof Error ? error.message : String(error) };
    }
  }
  return Object.freeze({ binding, preview: (edit: GizmoEdit) => result(edit, false), finish: (edit: GizmoEdit) => result(edit, true) });
}
