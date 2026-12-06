import { HUMANOID_BONES, discoverHumanoidBones, normalizedBoneRotation, localBoneQuaternion } from "./bone-gizmo.ts";
import type { HumanoidPose, BoneGizmoEdit, NormalizedHumanoid } from "./bone-gizmo.ts";
import { compileClip } from "../companion-clip-v2/compile.ts";
import { sampleTrack } from "../companion-clip-v2/track.ts";
import type { CaptureInputs } from "../companion-clip-v2/track.ts";
import type { ValueInputs } from "../companion-clip-v2/value.ts";
import { IDENTITY } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import type { AuthorGizmoView } from "./bridge.ts";
import type { GizmoBinding, GizmoEdit, GizmoTransform } from "./gizmo.ts";
import type { StudioAsset } from "./asset.ts";
import { limbBaseline } from "./limb-baseline.ts";
import type { LimbNode } from "./limb-baseline.ts";
import type { LimbContext } from "./limb-context.ts";
import { createLimbViewport } from "./limb-viewport.ts";
import { extensionHandle } from "./limb-handle-math.ts";

interface Mesh {
  visible: boolean;
  position: { fromArray(value: readonly number[]): void; toArray(): number[] };
  quaternion: { fromArray(value: readonly number[]): void; toArray(): number[] };
}
interface StageOptions {
  mesh: Mesh;
  poleMesh: Mesh;
  poleTether?(pole: Vec3 | undefined, effector?: string): void;
  transform: { attach(mesh: Mesh): void; detach(): void; setMode(mode: "translate" | "rotate"): void; setSpace(space: "local" | "world"): void };
  getFrame(): { host: ValueInputs & CaptureInputs & { base?(): { hips?: Vec3; hipsHeightRatio?: number } }; total: number } | undefined;
  asset(): StudioAsset | undefined;
  active(): void;
  humanoid?(): NormalizedHumanoid<LimbNode> | undefined;
  vrm0?(): boolean;
  hipsWorld?(): [number, number, number] | undefined;
}
/** Uses the playback host and the engine's own cue sampler; no parallel coordinate model. */
export function createStudioStageAuthoring(options: StageOptions) {
  let binding: GizmoBinding | null = null, start: Vec3 = [0, 0, 0], eye: Vec3 = [0, 0, 0];
  let dragging = false, deltaScale = 1;
  let activeMesh = options.mesh, orientation: Quat = IDENTITY;
  let view: AuthorGizmoView = { transformMode: "translate", space: "local", editable: false };
  function set(next: GizmoBinding | null, step?: unknown, nextView?: AuthorGizmoView) {
    binding = next;
    if (dragging) return;
    view = nextView ?? { transformMode: "translate", space: "local", editable: next?.mode !== "readonly" };
    options.transform.setMode(view.transformMode);
    options.transform.setSpace(view.space);
    activeMesh = next?.slot === "pole" ? options.poleMesh : options.mesh;
    options.mesh.visible = options.poleMesh.visible = false;
    options.poleTether?.(undefined);
    options.transform.detach();
    const frame = options.getFrame(), asset = options.asset();
    if (!next || !frame || !asset || !Array.isArray(step)) {
      return;
    }
    const clip = compileClip({ ...asset.document, steps: [step] }, asset.program.closure.clips);
    const cue = [...clip.tracks.values()].flat()[0];
    if (!cue) return;
    const channel = sampleTrack({ cue, fraction: 1, totalAtCue: frame.total, blendWeight: 1, maskWeight: 1,
      frame: { inputs: frame.host, total: frame.total, scrub: true, phases: new Map() }, memory: {} }, frame.host);
    let point: Vec3 | undefined, pole: Vec3 | undefined;
    orientation = IDENTITY;
    deltaScale = 1;
    if (channel?.kind === "ik") {
      point = channel.point; pole = channel.pole;
      orientation = channel.rotation ?? IDENTITY;
    }
    else if (channel?.kind === "hips") {
      point = channel.position;
      orientation = channel.rotation ?? IDENTITY;
      if (channel.relative) {
        const base = frame.host.base?.();
        deltaScale = base?.hipsHeightRatio ?? 1;
        point = point.map((value, i) => (base?.hips?.[i] ?? 0) + value * deltaScale) as unknown as Vec3;
      }
    }
    else if (channel?.kind === "prop") { point = channel.transform.position; orientation = channel.transform.rotation; }
    else if (channel?.kind === "look") {
      eye = frame.host.anchor("head")?.position ?? [0, 0, 0];
      if ("point" in channel) point = channel.point;
      else {
        const yaw = channel.yaw * Math.PI / 180, pitch = channel.pitch * Math.PI / 180;
        point = [eye[0] + Math.sin(yaw) * 1.6, eye[1] + Math.sin(pitch) * 1.6,
          eye[2] + Math.cos(yaw) * Math.cos(pitch) * 1.6];
      }
    }
    options.mesh.visible = !!point;
    if (point) options.mesh.position.fromArray(point);
    options.poleMesh.visible = !!pole;
    if (pole) options.poleMesh.position.fromArray(pole);
    options.mesh.quaternion.fromArray(orientation);
    options.poleMesh.quaternion.fromArray(orientation);
    options.poleTether?.(pole, channel?.kind === "ik" ? channel.effector : undefined);
    start = activeMesh.position.toArray() as unknown as Vec3;
    if (activeMesh.visible && view.editable) options.transform.attach(activeMesh);
    options.active();
  }
  function hipsPosition(): [number, number, number] | undefined {
    const world = options.hipsWorld?.(), base = options.getFrame()?.host.base?.();
    if (!world || !base?.hips) return;
    const ratio = base.hipsHeightRatio ?? 1;
    if (!Number.isFinite(ratio) || ratio <= 0) return;
    return world.map((value, i) => (value - base.hips![i]!) / ratio) as [number, number, number];
  }
  return {
    set,
    hipsPosition,
    /** Classic stage entry points for the Phase 3 direct-manipulation layer. */
    limbViewport: createLimbViewport,
    poleExtension: extensionHandle,
    limbContext(): LimbContext | undefined {
      const humanoid = options.humanoid?.(), frame = options.getFrame(), asset = options.asset();
      if (!humanoid || !frame || !asset) return;
      const clip = asset.program.clips.get(asset.program.closure.root);
      if (!clip) return;
      const sources = asset.engine.createPlayback(asset.program).eval(frame.total, frame.host, { scrub: true }).sources;
      const source = sources[0];
      if (!source) return;
      return { baseline: limbBaseline(humanoid, options.vrm0?.()), host: frame.host, sources,
        own: { source, clip, document: asset.document } };
    },
    boneNames: HUMANOID_BONES,
    boneQuaternion: localBoneQuaternion,
    humanoidPose(): HumanoidPose {
      const pose: HumanoidPose = {};
      for (const [name, node] of discoverHumanoidBones(options.humanoid?.())) {
        pose[name] = normalizedBoneRotation(node.quaternion.toArray(), options.vrm0?.());
      }
      return pose;
    },
    boneEdit(bone: string, translated = false): BoneGizmoEdit | undefined {
      const node = discoverHumanoidBones(options.humanoid?.()).get(bone);
      if (!node) return;
      const rotation = normalizedBoneRotation(node.quaternion.toArray(), options.vrm0?.());
      const position = bone === "hips" && translated ? hipsPosition() : undefined;
      return { bone, rotation, ...(position ? { position } : {}) };
    },
    enabled: () => binding !== null,
    drag(value: boolean) {
      dragging = value;
      if (value) {
        start = activeMesh.position.toArray() as unknown as Vec3;
        orientation = activeMesh.quaternion.toArray() as unknown as Quat;
      }
    },
    basis(next: GizmoBinding): GizmoTransform | undefined {
      if (next.basis.kind === "world") return { rotation: IDENTITY, orientation };
      const anchor = options.getFrame()?.host.anchor(next.basis.anchor ?? "hips");
      return anchor && { rotation: next.basis.kind === "relative" ? anchor.relativeRotation ?? anchor.rotation : anchor.rotation,
        scale: next.basis.kind === "relative" ? anchor.relativeScale ?? 1 : 1, orientation };
    },
    edit(): GizmoEdit | undefined {
      if (!binding || !view.editable || !activeMesh.visible) return;
      if (view.transformMode === "rotate") return { kind: "rotation", rotation: activeMesh.quaternion.toArray() as unknown as Quat };
      if (binding.mode === "readonly") return;
      const position = activeMesh.position.toArray();
      if (binding.mode === "dir") {
        const dx = position[0]! - eye[0], dy = position[1]! - eye[1], dz = position[2]! - eye[2];
        const pitch = Math.asin(Math.max(-1, Math.min(1, dy / 1.6)));
        return { kind: "direction", yaw: Math.atan2(dx, dz / Math.max(.0001, Math.cos(pitch))) * 180 / Math.PI, pitch: pitch * 180 / Math.PI };
      }
      return { kind: "world-delta", delta: position.map((value, index) => (value - start[index]!) / deltaScale) as unknown as Vec3 };
    }
  };
}
