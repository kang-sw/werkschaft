import type { SceneContext, SceneInstance } from "../types.ts";
import { SCENE_VIEWS, resolveSceneView } from "../views.ts";
import type { TodPresets } from "../tod.ts";
import type { Vector3 } from "../three-types.ts";
import { createShaders } from "./shaders.ts";
import { makeTerrain, buildTerrainGeometry, ROCK } from "./terrain.ts";
import { createScenery } from "./scenery.ts";
import { createWater } from "./water.ts";

export async function createScene({ THREE: runtime, engineApi, signal, quality }: SceneContext): Promise<SceneInstance> {
  signal.throwIfAborted();
  const resources = engineApi.sceneResources(runtime), { THREE } = resources;
  const scene = new THREE.Scene();
  scene.name = "moraine";
  let water: ReturnType<typeof createWater> | undefined;
  try {
    const shaders = createShaders(engineApi), T = makeTerrain(engineApi), { H } = T;
    const { makeWorldMaterial, attachDepth } = engineApi.glsl;
    const { createSky } = engineApi.sky, { clamp } = engineApi.geom, shared = engineApi.shared;
    const geo = await buildTerrainGeometry(THREE, engineApi, T, signal);
    const { mat, depthMat } = makeWorldMaterial(THREE, {
      uniforms: { ...shared, uRock: { value: new THREE.Vector4(ROCK.x, ROCK.z, ROCK.rx * 1.08, ROCK.rz * 1.08) } },
      vertexShader: shaders.TERRAIN_VERT, fragmentShader: shaders.TERRAIN_FRAG,
    });
    const terrain = new THREE.Mesh(geo, mat);
    attachDepth(terrain, depthMat); terrain.frustumCulled = false; scene.add(terrain);
    await engineApi.yieldBuild(signal);
    const anchor = await createScenery(THREE, engineApi, scene, T, shaders, signal);
    water = createWater(THREE, engineApi, scene, shaders, quality);
    // ---- sky: cumulus towers behind the Ten Peaks, a few flanking heaps
    const sky = createSky(THREE, shared, {
      seed: 23, cirrus: 0.55,
      clusters: [
        { x: -3400, y: 1500, z: -7600, size: 1300, height: 0.95, stretch: 1.8 },
        { x: 1200, y: 1700, z: -8600, size: 1500, height: 1.05, stretch: 1.7 },
        { x: 5200, y: 1450, z: -6600, size: 1150, height: 0.85, stretch: 1.9 },
        { x: -7000, y: 1800, z: -3000, size: 900, height: 0.8, stretch: 1.8 },
        { x: 7200, y: 1900, z: -2400, size: 950, height: 0.9, stretch: 1.7 },
        { x: -2400, y: 2300, z: 5200, size: 900, height: 0.9 },
        { x: 3400, y: 2100, z: 6200, size: 950, height: 1.0 },
        { x: 9000, y: 2200, z: 1500, size: 800, height: 0.85 },
      ],
    });
    scene.add(sky.group);

    // soft terrain occlusion of the sun for the companion (cached per sun direction)
    const svc = { key: '', val: 1 };
    function sunVisibility(p: Vector3, sunDir: Vector3) {
      if (sunDir.y <= 0) return 0;
      const key = `${sunDir.x.toFixed(3)}|${sunDir.y.toFixed(3)}|${sunDir.z.toFixed(3)}|${p.x.toFixed(1)}|${p.y.toFixed(1)}|${p.z.toFixed(1)}`;
      if (key === svc.key) return svc.val;
      let vis = 1;
      for (let d = 3; d < 6000 && vis > 0; d *= 1.08) {
        const clear = p.y + sunDir.y * d - H(p.x + sunDir.x * d, p.z + sunDir.z * d);
        vis = Math.min(vis, clamp(clear / (0.6 + d * 0.012), 0, 1));
      }
      svc.key = key; svc.val = vis;
      return vis;
    }

    const tod: TodPresets = {
      day: {
        sunEl: 50, sunAz: -150, sunColor: [1.0, 0.96, 0.9], sunI: 1.95,
        zenith: [0.10, 0.36, 0.86], horizon: [0.62, 0.82, 0.97], glow: [1.0, 0.95, 0.88], glowI: 0.2,
        ambSky: [0.50, 0.68, 1.0], ambSkyI: 0.55, ambGround: [0.45, 0.50, 0.40], ambGroundI: 0.3, shadowTint: [0.78, 0.88, 1.2],
        haze: [0.68, 0.80, 0.96], hazeDensity: 0.00009, hazeFalloff: 0.0009,
        cloudLit: [1.0, 0.98, 0.95], cloudShadow: [0.50, 0.58, 0.78], cirrus: 0.5, stars: 0, night: 0, lamp: 0,
        exposure: 0.82, bloom: 0.045, threshold: 1.25, rays: 0.25, rayColor: [1.0, 0.95, 0.85], streak: 0.02, ghost: 0.008,
        sat: 1.1, contrast: 1.05, gradeShadow: [-0.01, 0.0, 0.025], gradeHigh: [0.015, 0.008, -0.02], gain: [1, 1, 1], vignette: 0.2,
      },
      golden: {
        sunEl: 10, sunAz: 140, sunColor: [1.0, 0.66, 0.42], sunI: 2.5,
        zenith: [0.16, 0.30, 0.62], horizon: [1.0, 0.78, 0.60], glow: [1.0, 0.58, 0.32], glowI: 0.8,
        ambSky: [0.52, 0.56, 0.78], ambSkyI: 0.5, ambGround: [0.62, 0.46, 0.34], ambGroundI: 0.36, shadowTint: [0.86, 0.88, 1.1],
        haze: [0.98, 0.76, 0.60], hazeDensity: 0.00011, hazeFalloff: 0.0009,
        cloudLit: [1.0, 0.80, 0.62], cloudShadow: [0.42, 0.42, 0.62], cirrus: 0.7, stars: 0, night: 0, lamp: 0,
        exposure: 0.95, bloom: 0.07, threshold: 1.1, rays: 0.6, rayColor: [1.0, 0.76, 0.5], streak: 0.05, ghost: 0.02,
        sat: 1.14, contrast: 1.06, gradeShadow: [0.0, -0.004, 0.04], gradeHigh: [0.03, 0.01, -0.03], gain: [1, 0.99, 0.97], vignette: 0.24,
      },
      blue: {
        sunEl: -5, sunAz: 100, sunColor: [1.0, 0.56, 0.55], sunI: 0.3,
        zenith: [0.05, 0.09, 0.28], horizon: [0.42, 0.42, 0.62], glow: [0.9, 0.5, 0.45], glowI: 0.55,
        ambSky: [0.38, 0.46, 0.82], ambSkyI: 0.45, ambGround: [0.25, 0.25, 0.32], ambGroundI: 0.22, shadowTint: [1, 1, 1],
        haze: [0.36, 0.40, 0.62], hazeDensity: 0.00012, hazeFalloff: 0.0009,
        cloudLit: [0.85, 0.62, 0.72], cloudShadow: [0.2, 0.22, 0.4], cirrus: 0.55, stars: 0.6, night: 1, lamp: 0,
        exposure: 1.25, bloom: 0.1, threshold: 0.9, rays: 0, rayColor: [0.8, 0.8, 1.0], streak: 0.06, ghost: 0.02,
        sat: 1.08, contrast: 1.04, gradeShadow: [-0.01, 0.0, 0.05], gradeHigh: [0.02, 0.0, -0.01], gain: [1, 1, 1], vignette: 0.26,
      },
    };

    await engineApi.yieldBuild(signal);
    signal.throwIfAborted();
    let disposed = false;
    const pose = { yaw: 0, pitch: 0, fov: 26 };
    return {
      id: "moraine", scene, anchor, far: 14000, shiftRefAspect: 1.0, sky, tod, views: SCENE_VIEWS.moraine, pose,
      setView(id) { resolveSceneView(SCENE_VIEWS.moraine, id); return false; },
      update(frame) {
        if (disposed) return;
        const s = clamp(frame.scroll, 0, 1);
        pose.pitch = s === 0 ? 0 : (-8 * Math.PI / 180) * s;
        pose.fov = 26 + 6 * s;
      },
      dock: { dist: 1.85, height: 1.38, fov: 26 },
      cascades: [
        { center: new THREE.Vector3(0, 20, -70), radius: 260, range: 12000, bias: 0.4 },
        { center: new THREE.Vector3(250, 300, -1500), radius: 2500, range: 12000, bias: 5 },
      ],
      sunVisibility,
      interiorLight: { parent: anchor, local: [-0.85, 0.55, 0.85], color: [1, 0.78, 0.55] },
      fx: { petal: "#e8b13a", tip: "#ffe07a", petals: 0.4, motes: 0.75 }, hazeBase: 0,
      beforeRender(frame) { if (!disposed) water!.beforeRender(frame); },
      resize(size, quality) { if (!disposed) water!.resize(size, quality); },
      dispose() {
        if (disposed) return;
        disposed = true;
        water!.dispose(); resources.dispose(); scene.remove(...scene.children);
      },
    };
  } catch (error) {
    water?.dispose(); resources.dispose(); scene.remove(...scene.children);
    throw error;
  }
}
