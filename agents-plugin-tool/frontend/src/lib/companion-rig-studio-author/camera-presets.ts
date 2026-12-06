export type CameraPreset = "full" | "upper" | "face" | "lhand" | "rhand";
export type StudioPoint = [number, number, number];
export interface HumanoidFramingPoints {
  hips?: StudioPoint;
  chest?: StudioPoint;
  head?: StudioPoint;
  leftHand?: StudioPoint;
  rightHand?: StudioPoint;
  min?: StudioPoint;
  max?: StudioPoint;
}
export interface CameraView { preset?: string; position: StudioPoint; target: StudioPoint; region?: StudioPoint; regionCenter?: StudioPoint }
export interface CameraState extends CameraView { preset: string }

const valid = (p: StudioPoint | undefined): p is StudioPoint => !!p && p.length === 3 && p.every(Number.isFinite);
const mix = (a: StudioPoint, b: StudioPoint, t: number): StudioPoint => a.map((v, i) => v + (b[i]! - v) * t) as StudioPoint;

/** Fit an axis-aligned humanoid region, including depth, to a perspective view.
 * Optional bones fall back to proportions of the loaded model's bounds. */
export function cameraPresetView(preset: CameraPreset, points: HumanoidFramingPoints = {}, aspect = 1, fov = 26, topInsetRatio = 0): CameraView {
  const headHint = valid(points.head) ? points.head : undefined;
  const hipsHint = valid(points.hips) ? points.hips : undefined;
  const heightHint = headHint && hipsHint ? Math.max(.1, Math.abs(headHint[1] - hipsHint[1]) / .41) : 1.7;
  const baseY = hipsHint ? hipsHint[1] - heightHint * .5 : headHint ? headHint[1] - heightHint * .91 : 0;
  const baseX = hipsHint?.[0] ?? headHint?.[0] ?? 0, baseZ = hipsHint?.[2] ?? headHint?.[2] ?? 0;
  const min: StudioPoint = valid(points.min) ? points.min : [baseX - heightHint * .23, baseY, baseZ - heightHint * .075];
  const max: StudioPoint = valid(points.max) && points.max.every((v, i) => v >= min[i]!)
    ? points.max : [min[0] + heightHint * .46, min[1] + heightHint, min[2] + heightHint * .15];
  const height = Math.max(.1, max[1] - min[1]);
  const center = mix(min, max, .5);
  const at = (ratio: number): StudioPoint => [center[0], min[1] + height * ratio, center[2]];
  const hips = valid(points.hips) ? points.hips : at(.5);
  const chest = valid(points.chest) ? points.chest : at(.7);
  const head = headHint ?? at(.91);
  let target = center, width = Math.max(height * .3, max[0] - min[0]), span = height;
  let depth = Math.max(0, max[2] - min[2]);
  if (preset === "upper") {
    const bottom = Math.min(hips[1], chest[1]);
    const top = Math.max(max[1], head[1] + height * .07);
    target = [chest[0], (bottom + top) / 2, chest[2]];
    span = Math.max(height * .35, top - bottom); width = height * .55;
  } else if (preset === "face") {
    target = [head[0], head[1] + height * .025, head[2]];
    span = height * .23; width = height * .19; depth = height * .15;
  } else if (preset === "lhand" || preset === "rhand") {
    const hand = preset === "lhand" ? points.leftHand : points.rightHand;
    target = valid(hand) ? [...hand] : [chest[0] + (preset === "lhand" ? 1 : -1) * height * .25, chest[1] - height * .15, chest[2]];
    span = width = height * .22; depth = height * .12;
  }
  const safeAspect = Number.isFinite(aspect) && aspect > 0 ? aspect : 1;
  const safeFov = Number.isFinite(fov) ? Math.max(5, Math.min(120, fov)) : 26;
  const tangent = Math.tan(safeFov * Math.PI / 360);
  const inset = Number.isFinite(topInsetRatio) ? Math.max(0, Math.min(.75, topInsetRatio)) : 0;
  const distance = Math.max(.15, Math.max(span / (2 * (1 - inset)), width / (2 * safeAspect)) * 1.18 / tangent + depth / 2);
  // Reserve the toolbar's screen band by shifting the fitted subject down,
  // keeping camera and target parallel to the original front view.
  // regionCenter keeps the unshifted box center so orthographic panes can
  // share the shifted target and still fit the whole region.
  const regionCenter = target;
  target = [target[0], target[1] + (distance - depth / 2) * tangent * inset, target[2]];
  return { preset, target, region: [width, span, depth], regionCenter, position: [target[0], target[1], target[2] + distance] };
}
