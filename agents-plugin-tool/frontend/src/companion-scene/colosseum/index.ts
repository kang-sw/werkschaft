import type { SceneContext, SceneInstance } from "../types.ts";
import type { TodPresets } from "../tod.ts";
import { createAmphitheatre } from "./amphitheatre.ts";
import { createCityscape } from "./cityscape.ts";
import { createElevator } from "./elevator.ts";
import { sceneResources } from "./allocations.ts";

export async function createScene({ THREE: runtime, engineApi, signal }: SceneContext): Promise<SceneInstance> {
  signal.throwIfAborted();
  const resources = sceneResources(runtime, engineApi);
  const { THREE } = resources;
  const scene = new THREE.Scene();
  scene.name = "colosseum";
  try {
    const world = await createAmphitheatre(THREE, engineApi, scene, signal);
    await engineApi.yieldBuild(signal);
    await createCityscape(THREE, engineApi, scene, signal, world);
    await engineApi.yieldBuild(signal);
    const elevator = createElevator(THREE, engineApi);
    scene.add(elevator.group);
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
      id: "colosseum", scene, anchor: elevator.anchor, far: 9000, sky, tod,
      dock: { dist: 1.7, height: 1.38, fov: 26 },
      cascades: [
        { center: new THREE.Vector3(0, 8, 12), radius: 128, range: 1200, bias: 0.12 },
        { center: new THREE.Vector3(0, 0, 0), radius: 1500, range: 6000, bias: 2.5 },
      ],
      interiorLight: { parent: elevator.cabin, local: [0, 2.3, 0.1], color: [1, 0.86, 0.7] },
      sunVisibility: elevator.roofShade,
      update(frame) { if (!disposed) elevator.update(frame); },
      dispose() {
        if (disposed) return;
        disposed = true;
        resources.dispose();
        scene.remove(...scene.children);
      },
    };
  } catch (error) {
    resources.dispose();
    scene.remove(...scene.children);
    throw error;
  }
}
