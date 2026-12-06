import type { ShaderPackSource } from "../contract-types.ts";
import type { ShaderPackHostFrame, ShaderPackSkyHost } from "../engine-types.ts";
import type { ShaderPackManifest } from "../manifest-types.ts";
import type { SkyEnvironmentFrame } from "../../scenery/types.ts";
import { reusableLighting } from "../engine-frame.ts";

export function pack(manifest: Partial<ShaderPackManifest> = {}, text: Record<string, string> = {}): ShaderPackSource {
  const m: ShaderPackManifest = { schema: "ws-shader-pack/v1", id: "engine-test", name: "Engine test",
    slots: ["companionStage", "gallery"], passes: [{ id: "out", type: "composite", frag: "out.glsl" }], ...manifest };
  return { id: m.id, layer: "dev", rev: "one", manifest: m, manifestText: JSON.stringify(m),
    text: { "out.glsl": "precision highp float;\nout vec4 o;\nvoid main(){o=vec4(1.);}", ...text }, images: {} };
}
export function hostFrame(): ShaderPackHostFrame {
  return { width: 320, height: 180, dpr: 2, y: 0, rows: 180, time: 0, timeOfDay: .5, season: 1,
    projection: [0, 0, 0, 0], fallbackLighting: reusableLighting(),
    camera: { distancePx: 0, maxScrollPx: 1000, frameHeightPx: 180, offsetPx: 12,
      pointerX: .8, pointerY: .2, pointerActive: true, win: [0, 0, 40, .5] } };
}
export function fakeSky(): { sky: ShaderPackSkyHost; calls: Array<{ name: string; value: unknown }>; env: SkyEnvironmentFrame } {
  const calls: Array<{ name: string; value: unknown }> = [];
  const env = { sunDir: [0, 1, 0], moonDir: [0, -1, 0], keyDir: [0, 1, 0],
    sunColor: [1, 1, 1], moonColor: [.2, .2, .3], keyCol: [1, 1, 1], zenith: [.1, .2, .3],
    horizon: [.3, .4, .5], sunGlow: [1, .8, .5], ambientColor: [.1, .1, .1], starAmt: 0,
    nightFactor: 0, fogBoost: .1, haze: .8, rainIntensity: .7, precipType: 1, precipIntensity: .7,
    wetness: .4, lightning: .2, coverage: .3, visibilityKm: 10, exposure: 1, windVec: [1, 2] } as unknown as SkyEnvironmentFrame;
  const binding = { bindSamplers: () => { calls.push({ name: "samplers", value: null }); }, getNoiseTexture: () => null };
  const sky: ShaderPackSkyHost = {
    select: spec => { calls.push({ name: "select", value: spec }); },
    update: time => { calls.push({ name: "update", value: time }); return env; },
    binding: () => binding,
    drawBackdrop: view => { calls.push({ name: "backdrop", value: view.camera.uAltitude }); },
    drawPrecipitation: (_view, options) => { calls.push({ name: "precip", value: { depth: options.depth, camera: [...options.camera], lens: [...options.lens] } }); return true; },
    precipitationActive: () => true, busy: () => false,
    onContextLost: () => { calls.push({ name: "lost", value: null }); },
    onContextRestored: () => { calls.push({ name: "restored", value: null }); },
  };
  return { sky, calls, env };
}

export function midwater(): ShaderPackSource {
  return pack({ camera: { companionStage: { source: "screens", pointerYawDeg: 4,
    altitudeKnots: [[0, -1.6], [.08, -.5], [.28, .5], [.45, 1.5], [1, 5]] } },
    targets: { scene: { size: "full", depth: true, mipmap: "lensWet" } },
    signals: [{ name: "follow", type: "spring", target: "uAltitude", frequencyHz: 1 }],
    cadence: { activeWhen: "breachActive || lensWet || skyBusy || precipActive", activeFps: 30, idleFps: 6 },
    passes: [
      { id: "sky", type: "ws-sky", profile: "rail-compact", layers: "ground" },
      { id: "water", type: "sim", preset: "lens-water-v3" },
      { id: "world", type: "buffer", target: "scene", frag: "world.glsl", clear: { color: [0, 0, 0, 0], depth: true }, depth: "always" },
      { id: "fish", type: "mesh", target: "scene", topology: "indexed", geometry: "fish.json", instanceData: "instances.json",
        vert: "fish.vert.glsl", frag: "fish.glsl", lifecycle: { when: "uAltitude < 0.9" }, depth: "lequal" },
      { id: "occluder", type: "buffer", target: "scene", frag: "out.glsl", colorWrite: false,
        lifecycle: { when: "precipActive && uAltitude < 0.9" }, depth: "always" },
      { id: "precip", type: "ws-precip", target: "scene", depth: true,
        camera: [0, "max(0.4, uAltitude)", "follow"], lens: ["camTilt", .15, 90] },
      { id: "out", type: "composite", frag: "lens.glsl", inputs: { uScene: "target:scene", uField: "sim:field", uTrail: "sim:trail" } },
    ] }, {
    "world.glsl": "#include <ws/env.glsl>\nout vec4 o; void main(){o=vec4(uAltitude);}",
    "fish.vert.glsl": "#include <ws/env.glsl>\nlayout(location=0) in vec3 aPos; void main(){gl_Position=uViewProj*vec4(aPos,1.);}",
    "fish.glsl": "#include <ws/env.glsl>\nout vec4 o; void main(){o=vec4(uQuality);}",
    "fish.json": JSON.stringify({ widths: [3], data: [0, 0, 0, 1, 0, 0, 0, 1, 0], indices: [0, 1, 2] }),
    "instances.json": JSON.stringify({ widths: [3], data: [0, 0, 0, 1, 1, 1] }),
    "lens.glsl": "#include <ws/env.glsl>\nuniform sampler2D uScene,uField,uTrail; uniform vec4 uWater; out vec4 o; void main(){o=texture(uScene,vec2(0.5));}",
  });
}
