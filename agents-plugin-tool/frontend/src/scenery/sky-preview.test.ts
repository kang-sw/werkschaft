import test from 'node:test';
import assert from 'node:assert/strict';
import { createSkyBase, createSkyBaseAsync } from './sky-base.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { BURST_FADE, RISE_SPEED } from './sky-presets.ts';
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

test('staged previews publish complete banks and freeze replacement geometry while live frames advance', t => {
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
  for (const stage of [...units.map(i => 'sky tier targets ' + i), ...preview]) {
    calls.length = 0;
    assert.equal(steps.next().value, stage);
    assert.equal(calls.filter(c => c.name === 'texStorage2D').length, stage.includes('targets') ? 3 : 0);
    const blits = calls.filter(c => c.name === 'blitFramebuffer');
    assert.equal(blits.length, stage.includes('unit') ? 1 : 0, stage);
    if (stage === 'sky preview unit 0') sky.stepBake(.25, .5);
    if (stage === 'sky preview unit 1') {
      assert.deepEqual(blits[0]!.args, [0, 0, 512, 128, 0, 0, 4096, 1024, gl.COLOR_BUFFER_BIT, gl.LINEAR]);
      // The nearest tier-2 column at .25 s is between two tier-1 columns.
      assert.equal(uploads(calls, 'uBakedPhase')[0]!.args[1], -1 / 4096);
    }
    if (stage === 'sky preview unit 4') {
      assert.equal((uploads(calls, 'uShadowPhase')[0]!.args[1] as number[])[0], -1 / 4096);
    }
    assert.equal(sky.getProfile().tier, 1);
    displayed().forEach((tex, i) => assert.equal(tex, old[i], stage));
    assert.ok(live.has(hero) && live.has(oldFbo));
  }
  gl.bindFramebuffer(gl.READ_FRAMEBUFFER, oldFbo);
  gl.activeTexture(gl.TEXTURE1);
  gl.bindTexture(gl.TEXTURE_2D, hero);
  assert.equal(steps.next().done, true);
  assert.equal(gl.getParameter(gl.READ_FRAMEBUFFER_BINDING), null);
  assert.equal(gl.getParameter(gl.TEXTURE_BINDING_2D), null);
  assert.equal(sky.getProfile().tier, 2);
  const info = sky.getDebugInfo();
  for (const i of units) {
    assert.notEqual(displayed()[i], old[i]);
    assert.equal(info.banks![i]!.timestamp, .25);
    assert.equal(info.banks![i]!.fade, 1);
  }
  assert.equal(info.bakePxThisFrame, 163840);
  calls.length = 0;
  sky.stepBake(0, .5);
  // Near layer, 256 tiles at nine per frame. The preview captured the first frame's EMA.
  const dt = 1 / 60 + (.25 - 1 / 60) * .08;
  const scroll = (.25 + Math.ceil(256 / 9) * dt + BURST_FADE / 2) * RISE_SPEED;
  assert.ok(Math.abs(Number(uploads(calls, 'uScroll')[0]!.args[1]) - scroll) < 1e-8);
  for (let i = 1; i < Math.ceil(256 / 9); i++) sky.stepBake(0, .5);
  assert.equal(sky.getDebugInfo().banks![3]!.fade, 0);
  sky.stepBake(BURST_FADE / 2, .65);
  assert.equal(sky.getDebugInfo().banks![3]!.fade, .5);
  sky.dispose();
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});

test('tier previews make bounded progress and publish atomically when live dawn frames evict both LUTs', t => {
  const { gl, calls, live } = fakeGL({ trackTextures: true });
  const sky = createSkyBase(gl, {});
  t.after(() => sky.dispose());
  const displayed = () => {
    const info = sky.getDebugInfo();
    return [...info.layerTextures, info.shadowTexture];
  };
  const frame = (n: number) => evaluateRuntimeBlend(new Date(2026, 6, 15, 6, 0, 0, 33 * n), 0.033 * n);
  sky.setRuntimeBlend(frame(0));
  sky.stepBake(0, 0);
  const old = displayed();
  const oldAirViewFbo = calls.find(c => c.name === 'framebufferTexture2D' && c.args[3] === old[2])!.framebuffer!;
  const steps = sky.tierSteps(2);
  const marks: string[] = [];
  let frozenSunY = 0;
  let unitRefreshes = 0;
  for (let n = 1; n <= 20; n++) {
    sky.setRuntimeBlend(frame(n));
    sky.stepBake(0.033, 0.033 * n);
    const stepSunY = sky.getSunDirection()[1]!;
    calls.length = 0;
    const stage = steps.next();
    if (stage.done) break;
    marks.push(stage.value);
    if (stage.value === 'sky preview atmosphere') frozenSunY = stepSunY;
    assert.equal(sky.getProfile().tier, 1, stage.value);
    assert.deepEqual(displayed(), old, stage.value);
    if (stage.value.startsWith('sky preview unit ') && stage.value !== 'sky preview unit 4') {
      assert.equal(calls.some(c => c.name === 'drawArrays' && c.framebuffer === oldAirViewFbo), false, stage.value);
      assert.equal((uploads(calls, 'uSunW')[0]!.args[1] as number[])[1], frozenSunY, stage.value);
      const sunY = uploads(calls, 'uSunY');
      if (sunY.length) {
        unitRefreshes++;
        assert.equal(sunY[0]!.args[1], frozenSunY, stage.value);
      }
    }
  }
  assert.deepEqual(marks, [...units.map(i => 'sky tier targets ' + i), ...preview]);
  assert.ok(unitRefreshes > 0);
  assert.equal(sky.getProfile().tier, 2);
  for (const i of units) assert.notEqual(displayed()[i], old[i]);
  sky.dispose();
  assert.equal(live.size, 0);
  assert.equal(gl.getError(), gl.NO_ERROR);
});
