import test from 'node:test';
import assert from 'node:assert/strict';
import { createSkyBase, createSkyBaseAsync } from './sky-base.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { BURST_FADE, RISE_SPEED, TRANSITION_FADE } from './sky-presets.ts';
import { fakeGL, type GLCall } from './testing/sky-fixture.ts';

const units = [0, 1, 3, 4];
const preview = ['sky preview atmosphere', ...units.map(i => 'sky preview unit ' + i)];
const uploads = (calls: GLCall[], name: string) => calls.filter(c =>
  c.name.startsWith('uniform') && (c.args[0] as { name: string }).name === name);

test('each staged upload, noise batch and preview returns the current caller bindings', async t => {
  const { gl, calls } = fakeGL({ trackTextures: true });
  const callers = [0, 1].map(i => ({
    draw: gl.createFramebuffer(), read: gl.createFramebuffer(), vao: gl.createVertexArray(),
    program: gl.createProgram(), buffer: gl.createBuffer(), viewport: [i, i, 200, 300] as const,
    tex: gl.createTexture(), volume: gl.createTexture(), active: gl.TEXTURE0 + i,
  }));
  let caller = callers[0]!;
  function bind() {
    caller = caller === callers[0] ? callers[1]! : callers[0]!;
    gl.useProgram(caller.program);
    gl.bindVertexArray(caller.vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, caller.buffer);
    gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, caller.draw);
    gl.bindFramebuffer(gl.READ_FRAMEBUFFER, caller.read);
    gl.viewport(...caller.viewport);
    gl.activeTexture(caller.active);
    gl.bindTexture(gl.TEXTURE_2D, caller.tex);
    gl.bindTexture(gl.TEXTURE_3D, caller.volume);
    gl.enable(gl.SCISSOR_TEST);
    gl.scissor(3, 4, 70, 90);
  }
  function check(stage: string) {
    assert.equal(gl.getParameter(gl.CURRENT_PROGRAM), caller.program, stage);
    assert.equal(gl.getParameter(gl.VERTEX_ARRAY_BINDING), caller.vao, stage);
    assert.equal(gl.getParameter(gl.ARRAY_BUFFER_BINDING), caller.buffer, stage);
    assert.equal(gl.getParameter(gl.DRAW_FRAMEBUFFER_BINDING), caller.draw, stage);
    assert.equal(gl.getParameter(gl.READ_FRAMEBUFFER_BINDING), caller.read, stage);
    assert.deepEqual(gl.getParameter(gl.VIEWPORT), caller.viewport, stage);
    assert.equal(gl.getParameter(gl.ACTIVE_TEXTURE), caller.active, stage);
    assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), caller.tex, stage);
    assert.equal(gl.getParameter(gl.TEXTURE_BINDING_3D), caller.volume, stage);
    assert.equal(gl.isEnabled(gl.SCISSOR_TEST), true, stage);
    assert.deepEqual(gl.getParameter(gl.SCISSOR_BOX), [3, 4, 70, 90], stage);
    assert.equal(gl.getError(), gl.NO_ERROR, stage);
  }
  const sky = await createSkyBaseAsync(gl, {}, {
    signal: new AbortController().signal, yieldTask: async () => bind(),
    onStage: ({ name }) => check(name),
  });
  t.after(() => sky.dispose());
  assert.ok(calls.some(c => c.name === 'generateMipmap'));
  for (const steps of [sky.previewSteps(), sky.tierSteps(2)]) {
    for (;;) {
      bind();
      const step = steps.next();
      check(step.done ? 'publication' : step.value);
      if (step.done) break;
    }
  }
});

test('staged cold previews publish a complete bank; tier targets carry the visible sky while live frames advance', t => {
  const { gl, calls, live } = fakeGL({ trackTextures: true });
  const sky = createSkyBase(gl, { windSpeed: 20, windAngleDeg: 90, morphTickMode: 'off' });
  t.after(() => sky.dispose());
  const displayed = () => {
    const info = sky.getDebugInfo();
    return [...info.layerTextures, info.shadowTexture];
  };
  const fallback = displayed();
  const cold = sky.previewSteps();
  for (const stage of preview) {
    assert.equal(cold.next().value, stage);
    displayed().forEach((tex, i) => assert.equal(tex, fallback[i], stage));
  }
  assert.equal(cold.next().done, true);
  sky.stepBake(.25, .25);
  const old = displayed(), hero = old[1]!;
  assert.notEqual(hero, fallback[1]);
  const oldFbo = calls.find(c => c.name === 'framebufferTexture2D' && c.args[3] === hero)!.framebuffer!;
  const steps = sky.tierSteps(2);
  for (const stage of units.map(i => 'sky tier targets ' + i)) {
    calls.length = 0;
    assert.equal(steps.next().value, stage);
    assert.equal(calls.filter(c => c.name === 'texStorage2D').length, 3);
    assert.equal(calls.filter(c => c.name === 'blitFramebuffer' || c.name === 'drawArrays').length, 0, stage);
    if (stage === 'sky tier targets 1') sky.stepBake(.25, .5);
    assert.equal(sky.getProfile().tier, 1);
    displayed().forEach((tex, i) => assert.equal(tex, old[i], stage));
    assert.ok(live.has(hero) && live.has(oldFbo));
  }
  const carried = sky.getDebugInfo().banks!;
  gl.bindFramebuffer(gl.READ_FRAMEBUFFER, oldFbo);
  gl.activeTexture(gl.TEXTURE1);
  gl.bindTexture(gl.TEXTURE_2D, hero);
  calls.length = 0;
  assert.equal(steps.next().done, true);
  assert.deepEqual(calls.filter(c => c.name === 'blitFramebuffer').map(c => c.args), [
    [0, 0, 1024, 256, 0, 0, 1024, 256, gl.COLOR_BUFFER_BIT, gl.LINEAR],
    [0, 0, 2048, 512, 0, 0, 4096, 1024, gl.COLOR_BUFFER_BIT, gl.LINEAR],
    [0, 0, 2048, 512, 0, 0, 2048, 512, gl.COLOR_BUFFER_BIT, gl.LINEAR],
    [0, 0, 256, 256, 0, 0, 256, 256, gl.COLOR_BUFFER_BIT, gl.LINEAR],
  ]);
  assert.equal(calls.filter(c => c.name === 'drawArrays').length, 0, 'publication draws no replacement preview');
  assert.equal(gl.getParameter(gl.READ_FRAMEBUFFER_BINDING), null);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), null);
  assert.equal(sky.getProfile().tier, 2);
  const info = sky.getDebugInfo();
  for (const i of units) {
    assert.notEqual(displayed()[i], old[i]);
    assert.deepEqual(info.banks![i], carried[i], 'the same baked sky, phase and fade stay on screen');
    assert.equal(info.banks![i]!.fade, 1);
  }
  calls.length = 0;
  sky.stepBake(0, .5);
  // The cold preview was still showing, so its first complete bake refines it quickly.
  // Near bakes first, but every layer predicts the end of the whole nine-tile-per-frame burst.
  let dt = 1 / 60;
  for (let i = 0; i < 2; i++) dt += (.25 - dt) * .08;
  const tiles = 64 + 1024 + 256 + 16;
  const scroll = (.5 + Math.ceil(tiles / 9) * dt + BURST_FADE / 2) * RISE_SPEED;
  assert.ok(Math.abs(Number(uploads(calls, 'uScroll')[0]!.args[1]) - scroll) < 1e-8);
  for (let i = 1; i < Math.ceil(256 / 9); i++) sky.stepBake(0, .5);
  assert.equal(sky.getDebugInfo().banks![3]!.fade, 0);
  sky.stepBake(BURST_FADE / 2, .65);
  assert.equal(sky.getDebugInfo().banks![3]!.fade, .5);
  sky.dispose();
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});

test('a tier change during a running crossfade carries both banks and publishes atomically under live dawn frames', t => {
  const { gl, calls, live } = fakeGL({ trackTextures: true });
  const sky = createSkyBase(gl, { seed: 42, morphTickMode: 'off' });
  t.after(() => sky.dispose());
  const displayed = () => {
    const info = sky.getDebugInfo();
    return [...info.layerTextures, info.shadowTexture];
  };
  let n = 0;
  const frame = (dt = 0.033) => {
    n++;
    sky.setRuntimeBlend(evaluateRuntimeBlend(new Date(2026, 6, 15, 6, 0, 0, 33 * n), 0.033 * n));
    sky.stepBake(dt, 0.033 * n);
    return sky.getDebugInfo().banks!;
  };
  frame(0);
  for (let i = 0; i < 2000 && sky.isTransitioning(); i++) frame();
  sky.setSeed(43);
  for (let i = 0; i < 400 && frame()[1]!.fade === 1; i++);
  for (let i = 0; i < 20; i++) frame();
  const old = displayed(), steps = sky.tierSteps(2);
  let fade = sky.getDebugInfo().banks![1]!.fade;
  assert.ok(fade > 0 && fade < 1);
  for (const mark of units.map(i => 'sky tier targets ' + i)) {
    const next = frame()[1]!.fade;
    assert.ok(next > fade, 'live crossfades keep running between allocation steps');
    fade = next;
    assert.equal(steps.next().value, mark);
    assert.equal(sky.getProfile().tier, 1, mark);
    assert.deepEqual(displayed(), old, mark);
  }
  calls.length = 0;
  const before = sky.getDebugInfo().banks;
  assert.equal(steps.next().done, true);
  assert.equal(calls.filter(c => c.name === 'blitFramebuffer').length, 8, 'both banks of all four layers');
  assert.equal(sky.getProfile().tier, 2);
  assert.deepEqual(sky.getDebugInfo().banks, before);
  for (const i of units) assert.notEqual(displayed()[i], old[i]);
  const step = frame()[1]!.fade - fade;
  assert.ok(step > 0 && step <= 0.033 / TRANSITION_FADE + 1e-9, 'the crossfade continues without a jump');
  sky.dispose();
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});
