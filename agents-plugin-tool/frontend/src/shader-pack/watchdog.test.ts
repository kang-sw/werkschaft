import assert from "node:assert/strict";
import test from "node:test";
import { createShaderPackEngine, shaderPackEngineInternals } from "./engine.ts";
import type { ShaderPackEngineEvent } from "./engine-types.ts";
import { recordingGL } from "./testing/recording-gl.ts";
import { timerGL } from "./testing/timer-gl.ts";
import { fakeSky, hostFrame, pack } from "./testing/engine-fixtures.ts";
import { WATCHDOG_QUERY_COUNT, WATCHDOG_RESTORE_WINDOW_MS } from "./watchdog.ts";
import { GOVERNOR_HEALTHY_MS, GOVERNOR_SAMPLES } from "./governor.ts";

test("default wall watchdog needs three consecutive >200ms frames; clear resets the streak", async () => {
  const r = recordingGL(); let extra = 201;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", now: () => 0, frameCostHook: () => extra });
  const events: ShaderPackEngineEvent[] = []; engine.subscribe(e => events.push(e));
  await engine.setShaderPack(pack());
  const f = hostFrame(); engine.render(f); engine.render(f); assert.equal(engine.stats().quarantined, false);
  extra = 1; engine.render(f); assert.equal(engine.stats().quarantined, false, "a fast frame resets the streak");
  extra = 200; engine.render(f); assert.equal(engine.stats().quarantined, false, "strict > threshold");
  extra = 201; engine.render(f); engine.render(f); assert.equal(engine.stats().quarantined, false);
  engine.render(f); assert.equal(engine.stats().quarantined, true);
  assert.equal(events.at(-1)?.type, "quarantine"); assert.ok(events.some(e => e.type === "quarantine" && e.reason === "slow-frames"));
  r.reset(); assert.equal(engine.render(f), false); assert.deepEqual(r.calls, []);
  engine.clearQuarantine(); engine.render(f); engine.render(f); assert.equal(engine.stats().quarantined, false);
  extra = 1; engine.render(f); engine.render(f); assert.equal(engine.stats().quarantined, false); engine.dispose();
});

test("wall span and frameCostHook add together; pressure emits quality and updates uQuality", async () => {
  const r = recordingGL(); let clock = 0;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", now: () => clock++, frameCostHook: () => 40 });
  const events: ShaderPackEngineEvent[] = []; engine.subscribe(e => events.push(e));
  await engine.setShaderPack(pack({}, { "out.glsl": "#include <ws/env.glsl>\nout vec4 o;void main(){o=vec4(uQuality);}" }));
  for (let i = 0; i < GOVERNOR_SAMPLES; i++) engine.render(hostFrame());
  assert.equal(engine.stats().quality, "low"); assert.ok(engine.stats().lastFrameMs > 40);
  assert.ok(events.some(e => e.type === "quality" && e.level === "low"));
  r.reset(); engine.render(hostFrame());
  assert.ok(r.calls.some(c => c.name === "uniform1f" && (c.args[0] as { name: string }).name === "uQuality" && c.args[1] === 0));
  engine.dispose();
});

test("engine governor waits a sustained healthy window, then promotes one level", async () => {
  const r = recordingGL(); let clock = 0;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", quality: "low", now: () => clock });
  await engine.setShaderPack(pack());
  for (clock = 0; clock < GOVERNOR_HEALTHY_MS; clock += 100) engine.render(hostFrame());
  assert.equal(engine.stats().quality, "low");
  engine.render(hostFrame()); assert.equal(engine.stats().quality, "balanced"); engine.dispose();
});

test("governor keeps a running pack and rejects a higher level whose target plan still exceeds its budget", async () => {
  const r = recordingGL(); let clock = 0;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", quality: "low", now: () => clock });
  await engine.setShaderPack(pack({ targets: { scene: { size: "full", format: "rgba16f" } } }));
  const f = hostFrame(); f.width = f.height = 40000;
  r.reset();
  for (clock = 0; clock <= GOVERNOR_HEALTHY_MS + 100; clock += 100) assert.equal(engine.render(f), true);
  assert.equal(engine.stats().quality, "low"); assert.equal(engine.stats().quarantined, false);
  assert.equal(r.calls.filter(c => c.name === "createTexture").length, 0, "retain the safe live targets"); engine.dispose();
});

test("timer results are asynchronous, hook cost belongs to the submitted query, pool is bounded and reused", async () => {
  const r = timerGL(); let extra = 200;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", now: () => 0, frameCostHook: () => extra });
  await engine.setShaderPack(pack()); assert.equal(r.state.allocations, WATCHDOG_QUERY_COUNT);
  const f = hostFrame(); r.reset();
  for (let i = 0; i < WATCHDOG_QUERY_COUNT + 2; i++) engine.render(f);
  assert.equal(r.state.allocations, WATCHDOG_QUERY_COUNT);
  assert.equal(r.calls.filter(c => c.name === "beginQuery").length, WATCHDOG_QUERY_COUNT);
  assert.equal(r.calls.some(c => c.name === "getQueryParameter" && c.args[1] === r.gl.QUERY_RESULT), false);
  assert.equal(engine.stats().quarantined, false, "unavailable queries never block or use the wall hook instead");
  extra = 0; r.state.available = true; engine.render(f);
  assert.equal(engine.stats().quarantined, true, "three measured GPU samples each include their original hook");
  r.reset(); engine.render(f); assert.equal(r.calls.length, 0);
  engine.clearQuarantine(); r.state.milliseconds = 1;
  r.reset();
  for (let i = 0; i < 10; i++) engine.render(f);
  assert.equal(r.state.allocations, WATCHDOG_QUERY_COUNT * 2); assert.equal(engine.stats().quarantined, false);
  assert.equal(r.calls.filter(c => c.name === "createQuery").length, 0);
  assert.equal(r.calls.some(c => c.name === "readPixels" || c.name === "finish"), false); engine.dispose();
  assert.equal(r.calls.filter(c => c.name === "deleteQuery").length, WATCHDOG_QUERY_COUNT);
});

test("disjoint discards pending samples and breaks consecutive slow-frame streaks", async () => {
  const r = timerGL(); r.state.milliseconds = 201;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", now: () => 0 });
  await engine.setShaderPack(pack()); const f = hostFrame();
  engine.render(f); r.state.available = true; engine.render(f); engine.render(f);
  assert.equal(engine.stats().quarantined, false);
  r.state.disjoint = true; r.reset(); engine.render(f);
  assert.equal(r.calls.some(c => c.name === "getQueryParameter" && c.args[1] === r.gl.QUERY_RESULT), false);
  assert.equal(r.calls.some(c => c.name === "beginQuery"), false, "do not submit into a disjoint interval");
  r.state.disjoint = false; engine.render(f); engine.render(f); engine.render(f);
  assert.equal(engine.stats().quarantined, false); engine.render(f);
  assert.equal(engine.stats().quarantined, true); engine.dispose();
});

test("second context loss within sixty seconds of restore quarantines the same revision without GL calls", async () => {
  const r = timerGL(), fake = fakeSky(); let clock = 0;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", now: () => clock, sky: fake.sky });
  await engine.setShaderPack(pack());
  r.reset(); engine.onContextLost(); assert.deepEqual(r.calls, []);
  assert.equal(engine.stats().quarantined, false); engine.onContextRestored();
  clock = WATCHDOG_RESTORE_WINDOW_MS;
  r.reset(); engine.onContextLost(); assert.equal(engine.stats().quarantined, true); assert.deepEqual(r.calls, []);
  engine.onContextRestored(); engine.render(hostFrame()); assert.deepEqual(r.calls, []);
  engine.clearQuarantine(); assert.equal(shaderPackEngineInternals(engine).contextLosses, 0);
  assert.equal(engine.stats().quarantined, false);
  assert.equal(fake.calls.filter(c => c.name === "restored").length, 2, "deferred sky restore runs at explicit reload");
  engine.onContextLost(); assert.equal(engine.stats().quarantined, false); engine.onContextRestored(); engine.dispose();
});

test("loss window expires, new revisions reset it, and an unbound watchdog makes zero GL calls", async () => {
  const r = timerGL(); let clock = 0;
  const engine = createShaderPackEngine(r.gl, { slot: "gallery", now: () => clock });
  r.reset(); engine.render(hostFrame()); engine.onContextLost(); engine.onContextRestored(); assert.deepEqual(r.calls, []);
  const source = pack(); await engine.setShaderPack(source);
  engine.onContextLost(); engine.onContextRestored(); clock = WATCHDOG_RESTORE_WINDOW_MS + 1;
  engine.onContextLost(); assert.equal(engine.stats().quarantined, false); engine.onContextRestored();
  await engine.setShaderPack({ ...source, rev: "next" });
  engine.onContextLost(); assert.equal(engine.stats().quarantined, false); engine.onContextRestored();
  await engine.setShaderPack(null); r.reset(); engine.render(hostFrame()); assert.deepEqual(r.calls, []); engine.dispose();
});
