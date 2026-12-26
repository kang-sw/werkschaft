import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildCity, prism, waterTank } from './ground-namsan-city.ts';
import { buildLandscape, buildTree, EYE, hill, LENS, pathDistance, street, SUMMIT } from './ground-namsan-land.ts';
import { packTrees } from './ground-namsan-forest.ts';
import { visibleLandscape, visibleLots } from './ground-namsan-visible.ts';
import { seasonWeights } from './ground-namsan.ts';
import { defaultGroundRegistry } from './ground-registry.ts';
import { buildCamera, DEG } from './math-utils.ts';
import { evaluateRuntimeBlend } from './runtime-blend.ts';
import { createSkyBase } from './sky-base.ts';
import { fakeGL } from './testing/sky-fixture.ts';
import type { GLCall } from './testing/sky-fixture.ts';

test('Namsan has a broad summit, a continuous rampart and a tower above the crest', () => {
  const land = buildLandscape();
  for (const [mesh, stride] of [[land,8], [buildTree(),7], [buildTree(true),7], [prism(false),6], [prism(true),6], [waterTank(),6], [waterTank(true),6]] as const) {
    assert.equal(mesh.vertices.length % stride, 0);
    assert.equal(mesh.indices.length % 3, 0);
    assert.ok(mesh.vertices.every(Number.isFinite));
    assert.ok(mesh.indices.every(i => i < mesh.vertices.length / stride));
  }
  const base = hill(...SUMMIT);
  assert.ok(base > 240 && base < 310);
  assert.ok(hill(-240,4550) > 175 && hill(365,4390) > 130);
  assert.ok(hill(-722,4350) > 120 && hill(503,4370) > 140, 'lower shoulders extend beyond the summit');
  const v = land.vertices;
  let top = 0, prevX = -Infinity, prevZ = 0, wall = 0;
  for (let i = 0; i < v.length; i += 8) {
    const x = v[i]!, y = v[i+1]!, z = v[i+2]!, kind = v[i+6]!;
    if (kind === 5) top = Math.max(top,y);
    if (kind !== 3) continue;
    if (wall) {
      const distance = Math.hypot(x-prevX,z-prevZ);
      assert.ok(distance < 11, 'no breaks at the bends');
      if (wall%2) assert.ok(distance > 1.5 && distance < 3, 'the footpath fits beside the parapet');
    }
    wall++;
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
  assert.ok(city.tanks.length > 12*40 && city.tanks.length % 12 === 0);
  const blocks = city.blocks;
  assert.deepEqual(city.glass,blocks.filter((_,i) => blocks[i-i%12+3] === 4));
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

test('Namsan keeps neighbouring street-level buildings separate at their actual bearings', () => {
  const { blocks } = buildCity();
  type Lot = { x: number; z: number; w: number; d: number; c: number; s: number };
  const lots: Lot[] = [];
  for (let i = 0; i < blocks.length; i += 12) {
    const x = blocks[i]!, z = blocks[i+2]!, kind = blocks[i+3]!;
    // Only the main volume starts three metres below the local street.
    if (kind < 1 || kind > 5 || z > 3350 || Math.abs(blocks[i+1]! + 3 - street(x,z)) > .001) continue;
    lots.push({ x, z, w: blocks[i+4]!, d: blocks[i+6]!, c: blocks[i+8]!, s: blocks[i+9]! });
  }
  assert.ok(lots.length > 1500);
  // Project both footprints onto each of the two street axes of a.
  function separated(a: Lot, b: Lot) {
    const dx = b.x-a.x, dz = b.z-a.z;
    const cos = Math.abs(a.c*b.c+a.s*b.s), sin = Math.abs(a.s*b.c-a.c*b.s);
    return 2*Math.abs(dx*a.c+dz*a.s) > a.w+cos*b.w+sin*b.d ||
      2*Math.abs(dz*a.c-dx*a.s) > a.d+sin*b.w+cos*b.d;
  }
  const span = Math.max(...lots.map(l => Math.hypot(l.w,l.d)));
  lots.sort((a,b) => a.z-b.z);
  for (let i = 0; i < lots.length; i++) {
    const a = lots[i]!;
    for (let j = i+1; j < lots.length; j++) {
      const b = lots[j]!;
      if (b.z-a.z > span) break;
      if (Math.abs(b.x-a.x) > span) continue;
      if (!separated(a,b) && !separated(b,a)) assert.fail(`overlap at (${a.x}, ${a.z}) and (${b.x}, ${b.z})`);
    }
  }
});

test('Namsan rooftop tanks sit above low-rise sheds and clear the wall', () => {
  const { tanks, blocks } = buildCity();
  const covers = new Map<string,number>();
  // Match the footprint centres after conversion to the instance format.
  for (let i = 0; i < blocks.length; i += 12) {
    if (blocks[i+3] !== 0 || blocks[i+5]! > .3 || blocks[i+4]! < 2) continue;
    const top = blocks[i+1]! + blocks[i+5]!;
    covers.set([blocks[i],blocks[i+2]].join('/'),top);
  }
  for (let i = 0; i < tanks.length; i += 12) {
    const x = tanks[i]!, y = tanks[i+1]!, z = tanks[i+2]!;
    if (z > 478 && z < 904) assert.ok(Math.abs(pathDistance(x,z)) > 10);
    const cover = covers.get([x,z].join('/'));
    assert.ok(cover !== undefined && Math.abs(y-cover) < .001);
  }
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
      if (key === 'getParameter') return (name: number) => {
        if (name === target.MAX_TEXTURE_SIZE || name === target.MAX_RENDERBUFFER_SIZE) return 2048;
        return name === target.SAMPLES ? 4 : target.getParameter(name);
      };
      if (key === 'getInternalformatParameter') return () => new Int32Array([4,2]);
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
    ground.render(camera,sky);
    assert.ok(first.calls.some(c => c.name === 'blitFramebuffer'));
    first.calls.length = 0;
    ground.onContextLost!();
    assert.equal(ground.render(camera,sky).drawCalls,0);
    assert.equal(first.calls.length,0);
    ground.onContextRestored!(next.gl);
    ground.render(camera,sky);
    assert.ok(!next.calls.some(c => c.name === 'blitFramebuffer'));
    ground.render(camera,sky);
    ground.render(camera,sky);
    assert.ok(next.calls.some(c => c.name === 'blitFramebuffer'));
    assert.ok(next.calls.some(c => c.name === 'drawArraysInstanced'));
    assert.ok(!next.calls.some(c => c.name === 'bindTexture' && first.live.has(c.args[1] as object)));
    assert.ok(values(next.calls,'uWeatherEnv').some(v => Number(v[1]) > .6));
  } finally {
    ground.dispose(); sky.dispose();
  }
  assert.equal(next.live.size,0);
  assert.equal(next.gl.getError(),next.gl.NO_ERROR);
});

test('settled Namsan redraws sky and glass against retained depth and invalidates every opaque input', () => {
  const { gl, calls, live } = cityGL();
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('namsan',gl);
  const env = { ...sky.getEnvironmentFrame() };
  const source = { ...sky, getEnvironmentFrame: () => env };
  const camera = buildCamera({ ...ground.getCameraDefaults(), width: 351, height: 558 });
  const input = { width: 351, height: 558, elapsed: 0, dt: .03, pointerX: 0, pointerY: 0,
    pointerActive: false, dragging: false, reducedMotion: false,
    seasonPhase: evaluateRuntimeBlend(new Date(2026,3,15),0,{ season: 'spring' }).seasonPhase };
  const has = (name: string) => calls.some(c => c.name === name);
  function draw() {
    calls.length = 0;
    input.elapsed += input.dt;
    const { drawCalls } = ground.renderFrame!(camera,source,input);
    assert.equal(drawCalls,calls.filter(c => c.name.startsWith('draw') && c.name !== 'drawBuffers').length);
    return drawCalls;
  }
  try {
    assert.ok(draw() > 6);
    assert.equal(draw(),7);
    assert.equal(calls.filter(c => c.name === 'framebufferRenderbuffer').length,2);
    assert.ok(has('framebufferTexture2D'));
    assert.equal(draw(),3);
    assert.ok(has('blitFramebuffer'));
    assert.ok(!has('clear') && !has('bufferData') && !has('texStorage2D'));
    const draws = calls.filter(c => c.name === 'drawElementsInstanced' || c.name === 'drawArrays');
    assert.ok(draws[0]!.framebuffer && draws[0]!.framebuffer === draws[1]!.framebuffer);
    assert.equal(draws[2]!.framebuffer,null);
    assert.ok(calls.some(c => c.name === 'depthFunc' && c.args[0] === gl.EQUAL));
    assert.ok(Number(draws[0]!.args[1])*Number(draws[0]!.args[4])/3 < 240000);

    // The moving clock accumulates against the last redraw, even if the
    // environment reuses a mutable frame object.
    env.keyCol = [...env.keyCol];
    env.keyCol[0] += .00004;
    assert.equal(draw(),3);
    env.keyCol[0] += .00004;
    assert.equal(draw(),6);
    assert.equal(draw(),7);
    for (const key of ['nightFactor','wetness','snowCover','lightning','fogBoost','overcast'] as const) {
      env[key] += .01;
      assert.equal(draw(),6,key);
      assert.equal(draw(),7,key);
      assert.equal(draw(),3,key);
    }
    input.seasonPhase = evaluateRuntimeBlend(new Date(2026,3,15),0,{ season: 'autumn' }).seasonPhase;
    assert.equal(draw(),6);
    assert.equal(draw(),7);
    assert.equal(draw(),3);
    env.keyDir = [0,.8,.6];
    assert.ok(draw() > 7);
    assert.equal(draw(),7);
    assert.equal(draw(),3);

    camera.yaw = .05;
    assert.equal(draw(),6);
    assert.ok(!has('blitFramebuffer'));
    assert.equal(draw(),7);
    assert.equal(draw(),3);
    camera.pitch = -.02;
    assert.equal(draw(),6);
    input.width = 826;
    input.height = 480;
    assert.equal(draw(),6);
    assert.ok(has('deleteRenderbuffer'));
    assert.equal(draw(),7);
    assert.equal(draw(),3);
    input.width = 1920;
    input.height = 1080;
    assert.equal(draw(),6);
    assert.equal(draw(),6);
    assert.ok(!has('renderbufferStorageMultisample'));
  } finally {
    ground.dispose();
    sky.dispose();
  }
  assert.equal(live.size,0);
  assert.equal(gl.getError(),gl.NO_ERROR);
});

test('Namsan keeps the full pan envelope while culling hidden terrain and outlying lots', () => {
  const land = buildLandscape(), visible = visibleLandscape(land);
  assert.ok(visible.length < .4*land.indices.length);
  // Preserve every original tower and rampart triangle.
  const start = land.indices.findIndex(i => land.vertices[8*i+6]! > 1);
  assert.ok(start > 0);
  assert.deepEqual(visible.slice(start-land.indices.length),land.indices.slice(start));

  const city = buildCity();
  for (const lots of [city.blocks,city.roofs,city.tanks]) {
    const kept = visibleLots(lots);
    assert.ok(kept.length < lots.length);
    const ids = new Set<number>();
    for (let i = 0; i < kept.length; i += 12) ids.add(kept[i+7]!);
    for (let i = 0; i < lots.length; i += 12) {
      if (ids.has(lots[i+7]!)) continue;
      // At the widest lens and both extreme eye shifts, every rejected
      // lot must lie entirely beyond a side or the lower screen edge.
      const x = lots[i]!, y = lots[i+1]!+lots[i+5]!, z = lots[i+2]!;
      const c = lots[i+8]!, s = lots[i+9]!;
      for (const dx of [-.5,.5]) for (const dz of [-.5,.5]) {
        const u = dx*lots[i+4]!, v = dz*lots[i+6]!;
        const px = x+c*u-s*v, pz = z+s*u+c*v;
        const pan = Math.tan(3*DEG), tilt = Math.tan(2*DEG);
        assert.ok(Math.abs(px) > pz*535/LENS+pan*(pz+85) ||
          EYE-y > pz*.572*507/LENS+tilt*(pz+85));
      }
    }
  }
});

test('tree relief tiles do not overlap or leave the texture on smaller WebGL devices', () => {
  const city = buildCity(), tree = buildTree();
  for (const limit of [2048,3072]) {
    const { width, height, tiles, boxes } = packTrees(city.trees,tree,limit);
    assert.ok(width <= limit && height <= limit);
    assert.equal(tiles.length,city.trees.length/2);
    const rows = new Map<number,number>();
    let bottom = 0;
    const order = Array.from({length: tiles.length/4},(_,i) => i*4);
    order.sort((a,b) => tiles[a+1]!-tiles[b+1]! || tiles[a]!-tiles[b]!);
    for (const i of order) {
      const x = tiles[i]!, y = tiles[i+1]!, w = tiles[i+2]!, h = tiles[i+3]!;
      assert.ok(w > 0 && h > 0 && x+w <= width && y+h <= height);
      if (!rows.has(y)) assert.ok(y >= bottom);
      assert.ok(x >= (rows.get(y) ?? 0));
      rows.set(y,x+w);
      bottom = Math.max(bottom,y+h);
      assert.ok(boxes[i]! < 0 && boxes[i+1]! < 0 && boxes[i+2]! > 0 && boxes[i+3]! > 0);
    }
  }
});

test('direct pan stays under budget even in snow and shares relief until the tree shape changes', () => {
  const { gl, calls, live } = cityGL();
  const sky = createSkyBase(fakeGL().gl, { profile: 'rail-compact' });
  const ground = defaultGroundRegistry.create('namsan',gl);
  const camera = buildCamera({ ...ground.getCameraDefaults(), width: 351, height: 558 });
  const env = { ...sky.getEnvironmentFrame(), precipEnabled: true, precipType: 2 as const, precipIntensity: 1 };
  const source = { ...sky, getEnvironmentFrame: () => env };
  const input = { width: 351, height: 558, elapsed: 0, dt: .03, pointerX: 0, pointerY: 0,
    pointerActive: false, dragging: false, reducedMotion: false };
  function pan(t: number) {
    camera.yaw += .001;
    calls.length = 0;
    const stats = ground.renderFrame!(camera,source,{ ...input, seasonPhase: { from: 'autumn', to: 'winter', t } });
    const draws = calls.filter(c => c.name.startsWith('draw'));
    assert.equal(stats.drawCalls,draws.length);
    const main = draws.filter(c => !c.framebuffer);
    const triangles = main.reduce((n,c) => n + (c.name === 'drawElementsInstanced'
      ? Number(c.args[1])*Number(c.args[4]) : Number(c.args[2])*Number(c.args[3] ?? 1))/3,0);
    assert.ok(triangles > 0 && triangles < 240000, String(triangles));
    assert.ok(main.some(c => c.name === 'drawArraysInstanced'));
    return draws.length-main.length;
  }
  try {
    const initial = pan(0);
    assert.ok(initial > 1);
    assert.equal(pan(.3),0);
    assert.equal(pan(.7),initial);
    assert.equal(pan(.700001),0);
    assert.equal(pan(1),initial);
    assert.equal(pan(1),0);
  } finally {
    ground.dispose();
    sky.dispose();
  }
  assert.equal(live.size,0);
  assert.equal(gl.getError(),gl.NO_ERROR);
});
