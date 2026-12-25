import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildCity, prism } from './ground-namsan-city.ts';
import { buildLandscape, buildTree, EYE, hill, LENS, SUMMIT } from './ground-namsan-land.ts';
import { seasonWeights } from './ground-namsan.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { createSkyBase } from './sky-base.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { GLCall } from './testing/sky-fixture.ts';

test('Namsan has a broad summit, a continuous rampart and a tower above the crest', () => {
  const land = buildLandscape();
  for (const [mesh, stride] of [[land,8], [buildTree(),7], [prism(false),6], [prism(true),6]] as const) {
    assert.equal(mesh.vertices.length % stride, 0);
    assert.equal(mesh.indices.length % 3, 0);
    assert.ok(mesh.vertices.every(Number.isFinite));
    assert.ok(mesh.indices.every(i => i < mesh.vertices.length / stride));
  }
  const base = hill(...SUMMIT);
  assert.ok(base > 240 && base < 310);
  assert.ok(hill(-240,4550) > 175 && hill(365,4390) > 130);
  const v = land.vertices;
  let top = 0, prevX = -Infinity, prevZ = 0, wall = 0;
  for (let i = 0; i < v.length; i += 8) {
    const x = v[i]!, y = v[i+1]!, z = v[i+2]!, kind = v[i+6]!;
    if (kind === 5) top = Math.max(top,y);
    if (kind !== 3) continue;
    if (wall++) assert.ok(Math.hypot(x-prevX,z-prevZ) < 11);
    prevX = x;
    prevZ = z;
  }
  assert.ok(wall > 180 && prevZ > 880);
  assert.ok(top-base > 230 && top-base < 245);
  const screenY = .428 - LENS/507*(top-EYE)/SUMMIT[1];
  assert.ok(screenY > .18 && screenY < .28);
});

test('seeded lots have stable identities and occupy distinct depths from the wall to the far skyline', () => {
  const city = buildCity();
  assert.deepEqual(city, buildCity());
  assert.ok(city.trees.length > 8*500 && city.roofs.length > 12*50);
  const blocks = city.blocks;
  let homes = 0, offices = 0, distant = 0;
  assert.equal(blocks.length % 12, 0);
  for (let i = 0; i < blocks.length; i += 12) {
    const z = blocks[i+2]!, kind = blocks[i+3]!;
    assert.ok(blocks[i+4]! > 0 && blocks[i+5]! > 0 && blocks[i+6]! > 0);
    if (kind === 1 && z < 900) homes++;
    if (kind === 4 && z < 2500 && blocks[i+5]! > 53) offices++;
    if (z > 5300) distant++;
  }
  assert.ok(homes > 200 && offices > 15 && distant > 250);
});

test('Namsan uses the gallery calendar phase and honours explicit seasons even during snow', () => {
  const date = new Date(2026,4,15);
  const { seasonPhase } = evaluateRuntimeBlend(date,0,{ weather: 'clear' });
  const w = seasonWeights(seasonPhase);
  assert.ok(w[0] > 0 && w[1] > 0 && w[0]+w[1] === 1);
  for (const [index,season] of (['spring','summer','autumn','winter'] as const).entries()) {
    const blend = evaluateRuntimeBlend(date,0,{ season, weather: 'snow' });
    assert.deepEqual(seasonWeights(blend.seasonPhase),[0,1,2,3].map(i => Number(i === index)));
  }
});

const values = (calls: GLCall[], name: string) => calls.filter(c =>
  c.name.startsWith('uniform') && (c.args[0] as { name?: string })?.name === name).map(c => c.args.slice(1));

function cityGL() {
  const f = fakeGL({ trackTextures: true });
  const gl = new Proxy(f.gl, {
    get(target, key) {
      if (key === 'getParameter') return (name: number) => name === target.MAX_TEXTURE_SIZE ? 2048 : target.getParameter(name);
      return Reflect.get(target,key);
    },
  });
  return { ...f, gl };
}

test('camera changes reuse sun depth, leaf fall invalidates it, and reduced motion holds the view', () => {
  const { gl, calls, live } = cityGL();
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('namsan',gl);
  const width = 826, height = 480;
  const view = { ...ground.getCameraDefaults(), width, height };
  const camera = buildCamera({ ...view, yaw: 3*DEG, pitch: -1.8*DEG });
  const input = { width, height, elapsed: 4, dt: .03, pointerX: 1, pointerY: 0,
    pointerActive: true, dragging: false, reducedMotion: false,
    seasonPhase: evaluateRuntimeBlend(new Date(2026,3,15),0).seasonPhase };
  const draws = () => calls.filter(c => c.name === 'drawElementsInstanced' || c.name === 'drawArrays');
  try {
    assert.equal(ground.label,'남산');
    calls.length = 0;
    const first = ground.renderFrame!(buildCamera(view),sky,input);
    assert.equal(draws().length,first.drawCalls);
    assert.ok(draws().some(c => c.framebuffer));
    calls.length = 0;
    const second = ground.renderFrame!(camera,sky,input);
    assert.equal(draws().length,second.drawCalls);
    assert.ok(second.drawCalls < first.drawCalls && draws().every(c => !c.framebuffer));
    const [dx,dy,pan,tilt] = values(calls,'uParallax')[0]! as number[];
    assert.equal(pan,Math.tan(camera.yaw));
    assert.equal(tilt,Math.tan(camera.pitch));
    assert.ok(dx! > 0 && dy! < 0);
    assert.ok(!calls.some(c => c.name === 'bufferData'));
    calls.length = 0;
    const winter = evaluateRuntimeBlend(new Date(2026,3,15),0,{season:'winter'});
    ground.renderFrame!(camera,sky,{ ...input, seasonPhase: winter.seasonPhase, reducedMotion: true });
    assert.ok(draws().some(c => c.framebuffer));
    assert.ok(values(calls,'uSeason').length > 0);
    for (const v of values(calls,'uSeason')) assert.deepEqual(v,[0,0,0,1]);
    for (const v of values(calls,'uParallax')) assert.deepEqual(v,[0,0,0,0]);
    assert.ok(!calls.some(c => c.name === 'bufferData'));
  } finally {
    ground.dispose(); ground.dispose(); sky.dispose();
  }
  assert.equal(live.size,0);
  assert.equal(gl.getError(),gl.NO_ERROR);
});

test('context restoration rebuilds city and weather resources on the new GL context', () => {
  const first = cityGL(), next = cityGL();
  const ground = defaultGroundRegistry.create('namsan',first.gl);
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const camera = buildCamera({ ...ground.getCameraDefaults(), width: 351, height: 558 });
  try {
    sky.applyWeatherState({ weather: 'snow', season: 'winter', precipType: 2, precipIntensity: 1 });
    ground.render(camera,sky);
    first.calls.length = 0;
    ground.onContextLost!();
    assert.equal(ground.render(camera,sky).drawCalls,0);
    assert.equal(first.calls.length,0);
    ground.onContextRestored!(next.gl);
    ground.render(camera,sky);
    assert.ok(next.calls.some(c => c.name === 'drawArraysInstanced'));
    assert.ok(!next.calls.some(c => c.name === 'bindTexture' && first.live.has(c.args[1] as object)));
    assert.ok(values(next.calls,'uWeatherEnv').some(v => Number(v[1]) > .6));
  } finally {
    ground.dispose(); sky.dispose();
  }
  assert.equal(next.live.size,0);
  assert.equal(next.gl.getError(),next.gl.NO_ERROR);
});
