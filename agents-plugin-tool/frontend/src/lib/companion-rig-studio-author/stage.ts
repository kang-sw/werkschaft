import { HUMANOID_BONES, discoverHumanoidBones, normalizedBoneRotation, localBoneQuaternion } from "./bone-gizmo.ts";
import type { HumanoidPose, BoneGizmoEdit, NormalizedHumanoid } from "./bone-gizmo.ts";
import { compileClip } from "../companion-clip-v2/compile.ts";
import { sampleTrack } from "../companion-clip-v2/track.ts";
import type { CaptureInputs } from "../companion-clip-v2/track.ts";
import type { ValueInputs } from "../companion-clip-v2/value.ts";
import type { Vec3 } from "../companion-clip-v2/math.ts";
import type { GizmoBinding, GizmoEdit, GizmoTransform } from "./gizmo.ts";
import type { StudioAsset } from "./asset.ts";

interface Mesh {
  visible: boolean;
  position: { fromArray(value: readonly number[]): void; toArray(): number[] };
}
interface StageOptions {
  mesh: Mesh;
  transform: { attach(mesh: Mesh): void; detach(): void };
  getFrame(): { host: ValueInputs & CaptureInputs & { base?(): { hips?: Vec3; hipsHeightRatio?: number } }; total: number } | undefined;
  asset(): StudioAsset | undefined;
  active(): void;
  humanoid?(): NormalizedHumanoid<{ quaternion: { toArray(): number[] } }> | undefined;
  vrm0?(): boolean;
  hipsWorld?(): [number, number, number] | undefined;
}
/** Uses the playback host and the engine's own cue sampler; no parallel coordinate model. */
export function createStudioStageAuthoring(options: StageOptions) {
  let binding: GizmoBinding | null = null, start: Vec3 = [0, 0, 0], eye: Vec3 = [0, 0, 0];
  let dragging = false, deltaScale = 1;
  function set(next: GizmoBinding | null, step?: unknown) {
    binding = next;
    if (dragging) return;
    const frame = options.getFrame(), asset = options.asset();
    if (!next || !frame || !asset || !Array.isArray(step)) {
      options.mesh.visible = false; options.transform.detach(); return;
    }
    const clip = compileClip({ ...asset.document, steps: [step] }, asset.program.closure.clips);
    const cue = [...clip.tracks.values()].flat()[0];
    if (!cue) return;
    const channel = sampleTrack({ cue, fraction: 1, totalAtCue: frame.total, blendWeight: 1, maskWeight: 1,
      frame: { inputs: frame.host, total: frame.total, scrub: true, phases: new Map() }, memory: {} }, frame.host);
    let point: Vec3 | undefined;
    deltaScale = 1;
    if (channel?.kind === "ik") point = next.slot === "pole" ? channel.pole : channel.point;
    else if (channel?.kind === "hips") {
      point = channel.position;
      if (channel.relative) {
        const base = frame.host.base?.();
        deltaScale = base?.hipsHeightRatio ?? 1;
        point = point.map((value, i) => (base?.hips?.[i] ?? 0) + value * deltaScale) as unknown as Vec3;
      }
    }
    else if (channel?.kind === "prop") point = channel.transform.position;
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
    if (point) { options.mesh.position.fromArray(point); start = [...point]; }
    if (point && next.mode !== "readonly") options.transform.attach(options.mesh);
    else options.transform.detach();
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
    drag(value: boolean) { dragging = value; if (value) start = options.mesh.position.toArray() as unknown as Vec3; },
    basis(next: GizmoBinding): GizmoTransform | undefined {
      if (next.basis.kind === "world") return { rotation: [0, 0, 0, 1] };
      const anchor = options.getFrame()?.host.anchor(next.basis.anchor ?? "hips");
      return anchor && { rotation: next.basis.kind === "relative" ? anchor.relativeRotation ?? anchor.rotation : anchor.rotation,
        scale: next.basis.kind === "relative" ? anchor.relativeScale ?? 1 : 1 };
    },
    edit(): GizmoEdit | undefined {
      if (!binding || binding.mode === "readonly") return;
      const position = options.mesh.position.toArray();
      if (binding.mode === "dir") {
        const dx = position[0]! - eye[0], dy = position[1]! - eye[1], dz = position[2]! - eye[2];
        const pitch = Math.asin(Math.max(-1, Math.min(1, dy / 1.6)));
        return { kind: "direction", yaw: Math.atan2(dx, dz / Math.max(.0001, Math.cos(pitch))) * 180 / Math.PI, pitch: pitch * 180 / Math.PI };
      }
      return { kind: "world-delta", delta: position.map((value, index) => (value - start[index]!) / deltaScale) as unknown as Vec3 };
    }
  };
}
