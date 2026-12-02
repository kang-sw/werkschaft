import type { PerspectiveCamera } from "./three-types.ts";

// Scene framing is authored for landscape docks. Below this aspect the vertical
// fov widens so the horizontal field never narrows further (tall pinned panels).
export const PORTRAIT_ASPECT = 0.6;
export function portraitFov(fov: number, aspect: number) {
  if (!(aspect > 0) || aspect >= PORTRAIT_ASPECT) return fov;
  return Math.atan(Math.tan(fov * Math.PI / 360) * PORTRAIT_ASPECT / aspect) * 360 / Math.PI;
}

// True when a scene's bottom-anchored shift lens applies at this aspect.
export function shiftLensActive(shiftRefAspect: number | undefined, aspect: number) {
  return typeof shiftRefAspect === "number" && shiftRefAspect > 0 && aspect > 0 && aspect < shiftRefAspect;
}

// Rebuilds both camera projection matrices from scratch every call, so no
// offset survives a scene, view or size change. A scene declaring
// `shiftRefAspect` keeps the left/right/bottom frustum of a camera at that
// reference aspect and extends only the top when the pane is narrower;
// otherwise the standard symmetric projection (with portrait fov widening)
// is used.
export function applyProjection(camera: PerspectiveCamera, baseFov: number, shiftRefAspect: number | undefined) {
  const shift = shiftLensActive(shiftRefAspect, camera.aspect);
  camera.fov = shift ? baseFov : portraitFov(baseFov, camera.aspect);
  camera.updateProjectionMatrix();
  if (!shift) return false;
  const ref = shiftRefAspect!, near = camera.near, far = camera.far;
  const topRef = near * Math.tan(baseFov * Math.PI / 360);
  const right = topRef * ref, left = -right, bottom = -topRef;
  const top = bottom + 2 * topRef * (ref / camera.aspect);
  const x = 2 * near / (right - left), y = 2 * near / (top - bottom);
  const a = (right + left) / (right - left), b = (top + bottom) / (top - bottom);
  const c = -(far + near) / (far - near), d = -2 * far * near / (far - near);
  const p = camera.projectionMatrix.elements, q = camera.projectionMatrixInverse.elements;
  p.fill(0);
  p[0] = x; p[5] = y; p[8] = a; p[9] = b; p[10] = c; p[11] = -1; p[14] = d;
  q.fill(0);
  q[0] = 1 / x; q[5] = 1 / y; q[11] = 1 / d; q[12] = a / x; q[13] = b / y; q[14] = -1; q[15] = c / d;
  return true;
}
