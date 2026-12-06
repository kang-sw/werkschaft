import type { SkyCameraState } from "../scenery/types.ts";
import type { ShaderPackSkyView } from "./engine-types.ts";

/** Sky draw calls retain this camera and its arrays for the adapter lifetime. */
export function createSkyCamera(): SkyCameraState {
  return { eye: [0, 0, 0], forward: [0, 0, -1], right: [1, 0, 0], up: [0, 1, 0],
    yaw: 0, pitch: 0, fovY: 0, aspect: 1, near: .35, far: 20000,
    tanHalfY: 0, tanHalfX: 0, width: 1, height: 1,
    proj: new Float32Array(16), view: new Float32Array(16), viewProj: new Float32Array(16) };
}

export function updateSkyCamera(out: SkyCameraState, view: ShaderPackSkyView): SkyCameraState {
  const c = view.camera, sy = Math.sin(c.uCamYaw), cy = Math.cos(c.uCamYaw);
  const sp = Math.sin(c.uCamPitch), cp = Math.cos(c.uCamPitch);
  for (let i = 0; i < 3; i++) { out.eye[i] = c.uCamPos[i]!; out.forward[i] = c.uCamForward[i]!; }
  out.right[0] = cy; out.right[1] = 0; out.right[2] = sy;
  out.up[0] = -sy * sp; out.up[1] = cp; out.up[2] = cy * sp;
  out.yaw = c.uCamYaw; out.pitch = c.uCamPitch; out.fovY = c.uFovY;
  out.width = view.frame.width; out.height = view.frame.height;
  out.aspect = out.width / Math.max(1, out.height);
  out.tanHalfY = Math.tan(out.fovY / 2); out.tanHalfX = out.tanHalfY * out.aspect;
  const v = out.view, p = out.proj, n = out.near, f = out.far;
  v.fill(0); p.fill(0);
  for (let i = 0; i < 3; i++) {
    v[i * 4] = out.right[i]!; v[i * 4 + 1] = out.up[i]!; v[i * 4 + 2] = -out.forward[i]!;
    v[12] = v[12]! - out.right[i]! * out.eye[i]!;
    v[13] = v[13]! - out.up[i]! * out.eye[i]!;
    v[14] = v[14]! + out.forward[i]! * out.eye[i]!;
  }
  v[15] = 1;
  p[0] = 1 / out.tanHalfX; p[5] = 1 / out.tanHalfY;
  p[10] = (f + n) / (n - f); p[11] = -1; p[14] = 2 * f * n / (n - f);
  out.viewProj.set(c.uViewProj);
  return out;
}
