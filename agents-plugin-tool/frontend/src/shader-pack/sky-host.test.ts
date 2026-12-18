import assert from "node:assert/strict";
import test from "node:test";
import { createStageSky, skyProfileKey } from "../companion-stage/sky-adapter.ts";
import { evaluateRuntimeBlend } from "../scenery/runtime-blend.ts";
import type { SkyCameraState } from "../scenery/types.ts";
import { PackCamera } from "./camera.ts";
import { createStageSkyHost } from "./sky-host-stage.ts";
import { createGallerySkyHost } from "./sky-host-gallery.ts";
import { hostFrame, fakeSky } from "./testing/engine-fixtures.ts";
import { recordingSkyGL } from "./testing/sky-gl.ts";
import { recordingGL } from "./testing/recording-gl.ts";

test("legacy presets select exactly the existing rail-compact layer mapping and allocation sequence", () => {
  for (const preset of ["ocean", "cloud", "meadow", "city", "forest", "earth"] as const) {
    const a = recordingSkyGL(), b = recordingSkyGL();
    const legacy = createStageSky(a.gl), direct = createStageSky(b.gl);
    const key = preset === "earth" ? null : preset === "cloud" ? "cirrus" : "ground";
    assert.equal(skyProfileKey(preset), key);
    legacy.applyWeatherState({ seed: 817, weather: "snow" }); direct.applyWeatherState({ seed: 817, weather: "snow" });
    legacy.setPreset(preset);
    const core = direct.selectProfile(key ? { profile: "rail-compact", layers: key } : null);
    assert.deepEqual(a.calls, b.calls, preset + " allocation and shader bytes");
    assert.equal(legacy.getProfileKey(), key); assert.equal(direct.getProfileKey(), key);
    if (core) {
      const before = b.calls.length;
      assert.equal(direct.selectProfile({ profile: "rail-compact", layers: key! }), core);
      assert.equal(b.calls.length, before, "same selection is idempotent");
      const environment = legacy.update(1)!;
      assert.equal(environment.profileId, "rail-compact");
      assert.deepEqual(environment.enabledLayers, key === "cirrus" ? ["cirrus"] : ["cirrus", "hero", "bank", "near", "shadow"]);
      assert.equal(legacy.getPrecipCount(), 900); assert.equal(environment.precipType, 2);
      assert.equal(legacy.needsActiveCadence(), true);
    } else assert.equal(legacy.update(1), null);
    legacy.dispose(); direct.dispose();
  }
});

test("stage host selects declared full profile, then precipitation-only ground; forwards the pack frame and lens", () => {
  const r = recordingSkyGL(), sky = createStageSkyHost(r.gl);
  sky.applyWeatherState({ seed: 817, weather: "rain", season: "winter", tod: "blue" });
  sky.setRuntimeBlend(evaluateRuntimeBlend(new Date(2024, 0, 15, 22), 0, null));
  sky.select({ sky: { profile: "full", layers: "cirrus" }, precip: false });
  let env = sky.update(1)!;
  assert.equal(env.profileId, "full"); assert.deepEqual(env.enabledLayers, ["cirrus"]);
  assert.equal(sky.precipitationActive(), false);
  sky.select({ sky: null, precip: true });
  env = sky.update(2)!;
  assert.equal(env.profileId, "rail-compact"); assert.equal(env.enabledLayers.length, 5);
  assert.equal(env.seed, 817); assert.equal(env.precipType, 1); assert.equal(env.nightFactor, 1);
  assert.equal(sky.precipitationActive(), true);
  assert.equal(sky.busy(), true, "cold sky is still baking");
  const frame = hostFrame(), camera = new PackCamera("companionStage").uniforms;
  camera.uWin.set([160, 90, 77, .4]); frame.y = 27; frame.rows = 81; frame.projection = [.1, .2, .3, .4];
  const view = { frame, camera, environment: env };
  r.reset();
  assert.equal(sky.drawPrecipitation(view, { depth: true, camera: [0, .4, 0], lens: [.23, .15, 90] }), true);
  const uniform = (name: string) => r.calls.find(c => c.name.startsWith("uniform") && (c.args[0] as { name: string }).name === name)?.args.slice(1);
  assert.deepEqual(uniform("uWin"), [160, 90, 0, camera.uWin[3]]);
  assert.deepEqual(uniform("uCam"), [0, .4, 0]); assert.deepEqual(uniform("uLens"), [.23, .15, 90]);
  assert.deepEqual(uniform("uProjection"), [.1, .2, .3, .4]);
  assert.deepEqual(uniform("uRes"), [320, 180]); assert.deepEqual(uniform("uDpr"), [2]);
  assert.equal(r.calls.find(c => c.name === "drawArraysInstanced")!.args[3], 900);
  assert.ok(r.calls.some(c => c.name === "enable" && c.args[0] === r.gl.DEPTH_TEST));
  assert.equal(camera.uWin[2], 77, "only the adapter's reusable Frame is cleared");
  r.reset(); sky.drawPrecipitation(view, { depth: false, camera: [1, 2, 3], lens: [.1, .2, 95] });
  assert.equal(r.calls.filter(c => c.name.startsWith("create")).length, 0, "reuse the precip renderer");
  const binding = sky.binding()!; r.reset(); binding.bindSamplers({} as WebGLProgram, 0, 7);
  for (const [i, name] of ["uCloudPrev0", "uCloudPrev1", "uCloudPrev3", "uCloudShadowPrev"].entries()) {
    assert.ok(r.calls.some(c => c.name === "uniform1i" && (c.args[0] as {name: string}).name === name && c.args[1] === 7 + i));
  }
  assert.ok(r.calls.some(c => c.name === "uniform4f" && (c.args[0] as {name: string}).name === "uCloudFade"));
  assert.ok(r.calls.some(c => c.name === "activeTexture" && c.args[0] === r.gl.TEXTURE0 + 7));
  assert.ok(binding.getNoiseTexture());
  sky.select(null); assert.equal(sky.update(3), null); assert.equal(sky.binding(), null);
  assert.equal(sky.busy(), false); assert.equal(sky.precipitationActive(), false); sky.dispose();
});

test("stage busy excludes precipitation after bakes settle; context restoration recreates precipitation", () => {
  const r = recordingSkyGL(), sky = createStageSkyHost(r.gl);
  sky.select({ sky: null, precip: true }); sky.applyWeatherState({ weather: "rain", seed: 817 });
  let env = sky.update(0)!;
  for (let i = 1; i < 150; i++) env = sky.update(i * .2)!;
  assert.equal(sky.precipitationActive(), true); assert.equal(sky.busy(), false);
  const frame = hostFrame(), camera = new PackCamera("companionStage").uniforms;
  const view = { frame, camera, environment: env }, options = { depth: true, camera: [0, .4, 0], lens: [.2, .15, 90] } as const;
  sky.drawPrecipitation(view, options);
  r.canvas.dispatchEvent(new Event("webglcontextlost", { cancelable: true }));
  sky.onContextLost!(); r.reset(); assert.equal(sky.update(31), null);
  assert.equal(sky.drawPrecipitation(view, options), false); assert.equal(r.calls.length, 0);
  sky.onContextRestored!(); view.environment = sky.update(32)!; r.reset(); sky.drawPrecipitation(view, options);
  assert.equal(r.calls.filter(c => c.name === "createProgram").length, 1); sky.dispose();
});

test("gallery only reads the externally stepped environment and reuses a complete camera on native samplers", () => {
  const r = recordingGL(), env = { ...fakeSky().env, precipEnabled: true };
  const calls: string[] = [], cameras: SkyCameraState[] = [];
  const sky = createGallerySkyHost({
    getEnvironmentFrame() { calls.push("environment"); return env; },
    isTransitioning: () => true,
    bindSamplers(gl, program, unit, prev) { assert.equal(prev, 7); assert.equal(gl, r.gl); assert.ok(program); assert.equal(unit, 4); calls.push("samplers"); return 9; },
    getPackNoiseTexture: () => null,
    drawSkyBackdrop(camera) { cameras.push(camera); calls.push("backdrop"); return 1; },
    drawPrecipitation(camera, depth) { cameras.push(camera); assert.equal(depth, true); calls.push("precip"); return 1; },
  }, r.gl);
  assert.equal(sky.update(1), null);
  sky.select({ sky: { profile: "rail-compact", layers: "cirrus" }, precip: true });
  assert.equal(sky.update(2), env); assert.equal(sky.busy(), true); assert.equal(sky.precipitationActive(), true);
  const c = new PackCamera("gallery", { gallery: { eye: [3, 4, 5], yawDeg: 30, pitchDeg: 20, fovYDeg: 60, idleBobMeters: 0 } });
  const frame = hostFrame();
  c.update({ ...frame.camera, dtSeconds: 0, timeSeconds: 0, width: frame.width, height: frame.height });
  const view = { frame, camera: c.uniforms, environment: env };
  sky.drawBackdrop(view); assert.equal(sky.drawPrecipitation(view, { depth: false, camera: [99, 99, 99], lens: [0, 1, 2] }), true);
  assert.equal(cameras[0], cameras[1]); const camera = cameras[0]!;
  assert.deepEqual(camera.eye, [3, 4, 5]); assert.deepEqual(camera.forward, [...c.uniforms.uCamForward]);
  assert.equal(camera.yaw, c.uniforms.uCamYaw); assert.equal(camera.pitch, c.uniforms.uCamPitch);
  assert.equal(camera.fovY, c.uniforms.uFovY); assert.equal(camera.tanHalfX, Math.tan(camera.fovY / 2) * 320 / 180);
  assert.deepEqual(camera.viewProj, c.uniforms.uViewProj);
  assert.ok(Math.abs(camera.right[0] - Math.cos(camera.yaw)) < 1e-9);
  assert.ok(Math.abs(camera.up[1] - Math.cos(camera.pitch)) < 1e-9);
  sky.binding()!.bindSamplers({} as WebGLProgram, 4, 7);
  assert.deepEqual(calls, ["environment", "environment", "backdrop", "precip", "samplers"]);
  // The fake intentionally has no stepBake: update cannot double-step it.
  sky.select(null); assert.equal(sky.binding(), null); assert.equal(sky.busy(), false);
});

test("stage sky forwards ambient pause to the core without GL work and restores it across profile selection", () => {
  const r = recordingSkyGL(), sky = createStageSky(r.gl);
  sky.setPreset("cloud");
  for (let i = 0; i < 400; i++) sky.update(0);
  r.reset();
  for (let i = 1; i <= 30; i++) sky.update(i / 6);
  assert.ok(r.calls.some(c => c.name === "drawArrays"), "unpaused ambient bakes");
  r.reset();
  sky.setAmbientPaused(true);
  assert.equal(r.calls.length, 0, "setAmbientPaused issues no GL work");
  for (let i = 31; i <= 60; i++) sky.update(i / 6);
  assert.equal(r.calls.filter(c => c.name === "drawArrays").length, 0, "paused ambient stays silent");
  r.reset();
  sky.setPreset("ocean");
  for (let i = 0; i < 400; i++) sky.update(0);
  r.reset();
  for (let i = 1; i <= 30; i++) sky.update(i / 6);
  assert.equal(r.calls.filter(c => c.name === "drawArrays").length, 0, "adapter restores ambient pause into a new profile core");
  sky.dispose();
  const h = recordingSkyGL(), host = createStageSkyHost(h.gl);
  host.select({ sky: { profile: "rail-compact", layers: "ground" }, precip: false });
  host.update(0);
  h.reset();
  host.setAmbientPaused(true);
  assert.equal(h.calls.length, 0, "pack stage sky host forwards pause without GL work");
  host.dispose();
});
