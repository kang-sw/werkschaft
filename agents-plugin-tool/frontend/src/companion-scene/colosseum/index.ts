import type { SceneContext, SceneInstance, ShadowSpec } from "../types.ts";
import type { TodPresets } from "../tod.ts";
import { createAmphitheatre } from "./amphitheatre.ts";
import { createCityscape } from "./cityscape.ts";
import { SCENE_VIEWS, resolveSceneView, type ColosseumViewId } from "../views.ts";
import { createElevator, MULLIONS_OPEN } from "./elevator.ts";

type Keys = readonly (readonly [number, number])[];
interface Viewpoint {
  shaft: { x: number; z: number }; psiRef: number;
  keys: { y: Keys; psi: Keys; tilt: Keys; fov: Keys };
  cascade: { center: [number, number, number]; radius: number } | null;
}
const VIEWPOINTS: Record<ColosseumViewId, Viewpoint> = {
  "grand-rim": {
    shaft: { x: 60, z: -200 }, psiRef: 200,
    keys: {
      y: [[0, 15], [0.45, 40], [1, 58]],
      psi: [[0, 200], [1, 198]],
      tilt: [[0, 6], [0.5, 1], [1, -8]],
      fov: [[0, 32], [1, 34]],
    },
    cascade: { center: [20, 8, -110], radius: 130 },
  },
  "sunbeam": {
    shaft: { x: 35, z: 20 }, psiRef: -58,
    keys: {
      y: [[0, 15], [0.5, 34], [1, 52]],
      psi: [[0, -58], [1, -61]],
      tilt: [[0, 9], [0.6, 5], [1, 0]],
      fov: [[0, 30], [1, 34]],
    },
    cascade: null,
  },
  "arch-portal": {
    shaft: { x: -140.4, z: 75.7 }, psiRef: 160,
    keys: {
      y: [[0, 4], [0.2, 9], [0.5, 25], [1, 34]],
      psi: [[0, 160], [1, 160]],
      tilt: [[0, 1], [0.3, 1], [0.6, -3], [1, -4]],
      fov: [[0, 28], [1, 32]],
    },
    cascade: { center: [-125, 8, 100], radius: 110 },
  },
  "facade": {
    shaft: { x: -200, z: -54 }, psiRef: 106,
    keys: {
      y: [[0, 10], [0.5, 32], [1, 58]],
      psi: [[0, 104], [1, 108]],
      tilt: [[0, 6], [0.5, 2], [1, -6]],
      fov: [[0, 36], [1, 38]],
    },
    cascade: { center: [-130, 10, -20], radius: 125 },
  },
  "sky-crown": {
    shaft: { x: -130, z: -20 }, psiRef: -58,
    keys: {
      y: [[0, 21], [0.5, 34], [1, 46]],
      psi: [[0, -58], [1, -62]],
      tilt: [[0, 6], [0.6, 1], [1, -5]],
      fov: [[0, 36], [1, 40]],
    },
    cascade: { center: [-180, 8, -90], radius: 130 },
  },
};

// Fritsch-Carlson tangents are prepared once per key curve, outside render ticks.
function curve(keys: Keys) {
  const n = keys.length;
  const d: number[] = [], m = new Array<number>(n);
  for (let i = 0; i < n - 1; i++) d.push((keys[i + 1]![1] - keys[i]![1]) / (keys[i + 1]![0] - keys[i]![0]));
  m[0] = d[0]!; m[n - 1] = d[n - 2]!;
  for (let i = 1; i < n - 1; i++) m[i] = d[i - 1]! * d[i]! <= 0 ? 0 : (d[i - 1]! + d[i]!) / 2;
  for (let i = 0; i < n - 1; i++) {
    if (d[i] === 0) { m[i] = 0; m[i + 1] = 0; continue; }
    const a = m[i]! / d[i]!, b = m[i + 1]! / d[i]!; const h = a * a + b * b;
    if (h > 9) { const t = 3 / Math.sqrt(h); m[i] = t * a * d[i]!; m[i + 1] = t * b * d[i]!; }
  }
  return function evalCurve(s: number) {
    if (n === 1 || s <= keys[0]![0]) return keys[0]![1];
    if (s >= keys[n - 1]![0]) return keys[n - 1]![1];
    let i = 0; while (s > keys[i + 1]![0]) i++;
    const s0 = keys[i]![0], v0 = keys[i]![1], s1 = keys[i + 1]![0], v1 = keys[i + 1]![1];
    const hh = s1 - s0, t = (s - s0) / hh;
    const t2 = t * t, t3 = t2 * t;
    return (2 * t3 - 3 * t2 + 1) * v0 + (t3 - 2 * t2 + t) * hh * m[i]! + (-2 * t3 + 3 * t2) * v1 + (t3 - t2) * hh * m[i + 1]!;
  };
}
const CURVES = Object.fromEntries(SCENE_VIEWS.colosseum.map(({ id }) => {
  const { keys } = VIEWPOINTS[id];
  return [id, { y: curve(keys.y), psi: curve(keys.psi), tilt: curve(keys.tilt), fov: curve(keys.fov) }];
})) as Record<ColosseumViewId, Record<keyof Viewpoint["keys"], (s: number) => number>>;

export async function createScene({ THREE: runtime, engineApi, signal, view }: SceneContext): Promise<SceneInstance> {
  signal.throwIfAborted();
  const resources = engineApi.sceneResources(runtime);
  const { THREE } = resources;
  const scene = new THREE.Scene();
  scene.name = "colosseum";
  let elevatorResources: ReturnType<typeof engineApi.sceneResources> | undefined;
  try {
    const world = await createAmphitheatre(THREE, engineApi, scene, signal);
    await engineApi.yieldBuild(signal);
    const { groundHeight } = await createCityscape(THREE, engineApi, scene, signal, world);
    await engineApi.yieldBuild(signal);
    let viewId = resolveSceneView(SCENE_VIEWS.colosseum, view).id;
    let vp = VIEWPOINTS[viewId], curves = CURVES[viewId];
    function buildElevator(scope: ReturnType<typeof engineApi.sceneResources>, targetVp: typeof vp, targetCurves: typeof curves) {
      const y0 = targetCurves.y(0), y1 = targetCurves.y(1);
      return createElevator(scope.THREE, engineApi, {
        ...targetVp.shaft, baseY: groundHeight(targetVp.shaft.x, targetVp.shaft.z),
        heading: -(targetVp.psiRef * Math.PI) / 180 - 0.58,
        levels: [y0, (y0 + y1) / 2, y1], top: y1 + 6, mullions: MULLIONS_OPEN,
      });
    }
    const initialScope = engineApi.sceneResources(runtime);
    elevatorResources = initialScope;
    // The lift rig is deliberately never added to the scene graph: the camera docks inside its cabin,
    // so its shaft and cabin meshes would sit in the lens. Its transforms still drive the companion
    // anchor, interior light, cabin roof shade and petal exclusion.
    let elevator = buildElevator(initialScope, vp, curves);
    function shadowCascades(): ShadowSpec[] {
      return [
        { center: new THREE.Vector3().fromArray(vp.cascade?.center ?? [0, 8, 12]), radius: vp.cascade?.radius ?? 128, range: 1200, bias: 0.12 },
        { center: new THREE.Vector3(0, 0, 0), radius: 1500, range: 6000, bias: 2.5 },
      ];
    }
    let cascades = shadowCascades();
    const interiorLight = { parent: elevator.cabin, local: [0, 2.3, 0.1] as [number, number, number], color: [1, 0.86, 0.7] as [number, number, number] };
    const pose = { yaw: 0, pitch: 0, fov: 26 };
    let scroll = 0, lastY: number | undefined;
    function applyScroll(s: number) {
      scroll = engineApi.geom.clamp(s, 0, 1);
      const y = curves.y(scroll), psi = curves.psi(scroll), tilt = curves.tilt(scroll), fov = curves.fov(scroll);
      const dir = lastY === undefined ? 0 : Math.sign(y - lastY);
      lastY = y;
      elevator.update(y, dir);
      pose.yaw = ((vp.psiRef - psi) * Math.PI) / 180;
      pose.pitch = (-tilt * Math.PI) / 180;
      pose.fov = fov;
    }
    applyScroll(0);
    const { createSky } = engineApi.sky, shared = engineApi.shared;
    // ---- sky (cumulus heaps arranged so golden hour back-lights them)
    const sky = createSky(THREE, shared, {
      seed: 11, cirrus: 0.6,
      clusters: [
        { x: -2700, y: 1250, z: -3500, size: 520, height: 1.25 },
        { x: -1000, y: 1450, z: -4300, size: 620, height: 1.4 },
        { x: 1700, y: 1350, z: -3900, size: 470, height: 1.1 },
        { x: 3600, y: 1200, z: -1700, size: 420 },
        { x: -4300, y: 1250, z: -1300, size: 500, height: 0.9 },
        { x: -3100, y: 1550, z: 2700, size: 560 },
        { x: 2500, y: 1400, z: 3400, size: 520, height: 1.2 },
        { x: 500, y: 1650, z: 5200, size: 680, height: 1.3 },
        { x: -5300, y: 1450, z: -4900, size: 680 },
        { x: 4900, y: 1400, z: -5200, size: 600, height: 1.1 },
        { x: -200, y: 1500, z: -6400, size: 760, height: 1.5 },
      ],
    });
    scene.add(sky.group);

    const tod: TodPresets = {
      day: {
        sunEl: 55, sunAz: 160, sunColor: [1.0, 0.96, 0.88], sunI: 1.95,
        zenith: [0.09, 0.33, 0.84], horizon: [0.64, 0.84, 0.98], glow: [1.0, 0.95, 0.86], glowI: 0.25,
        ambSky: [0.55, 0.70, 0.98], ambSkyI: 0.55, ambGround: [0.62, 0.55, 0.45], ambGroundI: 0.34, shadowTint: [0.80, 0.86, 1.18],
        haze: [0.70, 0.80, 0.95], hazeDensity: 0.00024, hazeFalloff: 0.0012,
        cloudLit: [1.0, 0.98, 0.95], cloudShadow: [0.50, 0.58, 0.78], cirrus: 0.55, stars: 0, night: 0, lamp: 0,
        exposure: 0.82, bloom: 0.045, threshold: 1.25, rays: 0.3, rayColor: [1.0, 0.95, 0.85], streak: 0.025, ghost: 0.01,
        sat: 1.1, contrast: 1.05, gradeShadow: [-0.01, 0.0, 0.025], gradeHigh: [0.015, 0.008, -0.02], gain: [1, 1, 1], vignette: 0.2,
      },
      golden: {
        sunEl: 7, sunAz: -40, sunColor: [1.0, 0.70, 0.42], sunI: 2.6,
        zenith: [0.17, 0.30, 0.62], horizon: [1.0, 0.77, 0.54], glow: [1.0, 0.56, 0.26], glowI: 0.9,
        ambSky: [0.42, 0.58, 0.86], ambSkyI: 0.45, ambGround: [0.70, 0.46, 0.30], ambGroundI: 0.4, shadowTint: [0.80, 0.88, 1.22],
        haze: [1.0, 0.73, 0.52], hazeDensity: 0.0003, hazeFalloff: 0.001,
        cloudLit: [1.0, 0.82, 0.64], cloudShadow: [0.44, 0.41, 0.62], cirrus: 0.75, stars: 0, night: 0, lamp: 0,
        exposure: 1.0, bloom: 0.075, threshold: 1.1, rays: 1.0, rayColor: [1.0, 0.76, 0.46], streak: 0.055, ghost: 0.028,
        sat: 1.14, contrast: 1.06, gradeShadow: [0.0, -0.005, 0.04], gradeHigh: [0.03, 0.01, -0.03], gain: [1, 0.99, 0.97], vignette: 0.24,
      },
      blue: {
        sunEl: -5, sunAz: -60, sunColor: [1.0, 0.56, 0.52], sunI: 0.3,
        zenith: [0.06, 0.10, 0.31], horizon: [0.44, 0.42, 0.64], glow: [0.96, 0.52, 0.40], glowI: 0.65,
        ambSky: [0.40, 0.46, 0.80], ambSkyI: 0.42, ambGround: [0.32, 0.27, 0.32], ambGroundI: 0.24, shadowTint: [1, 1, 1],
        haze: [0.40, 0.42, 0.62], hazeDensity: 0.00034, hazeFalloff: 0.0011,
        cloudLit: [0.88, 0.62, 0.70], cloudShadow: [0.22, 0.24, 0.42], cirrus: 0.6, stars: 0.35, night: 1, lamp: 1,
        exposure: 1.2, bloom: 0.11, threshold: 0.9, rays: 0, rayColor: [0.8, 0.8, 1.0], streak: 0.07, ghost: 0.02,
        sat: 1.08, contrast: 1.04, gradeShadow: [-0.01, 0.0, 0.05], gradeHigh: [0.02, 0.0, -0.01], gain: [1, 1, 1], vignette: 0.26,
      },
    };

    signal.throwIfAborted();
    let disposed = false;
    return {
      id: "colosseum", scene, far: 9000, shiftRefAspect: 0.75, sky, tod, views: SCENE_VIEWS.colosseum, pose,
      dock: { dist: 1.7, height: 1.38, fov: 26 },
      get anchor() { return elevator.anchor; },
      get cascades() { return cascades; },
      get interiorLight() { return interiorLight; },
      get sunVisibility() { return elevator.roofShade; },
      exclude: () => disposed ? null : elevator.exclude(),
      setView(id) {
        const nextId = resolveSceneView(SCENE_VIEWS.colosseum, id).id;
        if (disposed || nextId === viewId) return false;
        const nextVp = VIEWPOINTS[nextId], nextCurves = CURVES[nextId];
        const nextScope = engineApi.sceneResources(runtime);
        let nextElevator: ReturnType<typeof createElevator>;
        try {
          nextElevator = buildElevator(nextScope, nextVp, nextCurves);
        } catch (error) {
          nextScope.dispose();
          throw error;
        }
        elevatorResources!.dispose();
        elevatorResources = nextScope;
        viewId = nextId; vp = nextVp; curves = nextCurves;
        elevator = nextElevator;
        cascades = shadowCascades(); interiorLight.parent = elevator.cabin;
        lastY = undefined; applyScroll(scroll);
        return true;
      },
      update(frame) { if (!disposed) applyScroll(frame.scroll); },
      dispose() {
        if (disposed) return;
        disposed = true;
        elevatorResources?.dispose(); resources.dispose();
        scene.remove(...scene.children);
      },
    };
  } catch (error) {
    elevatorResources?.dispose(); resources.dispose();
    scene.remove(...scene.children);
    throw error;
  }
}
