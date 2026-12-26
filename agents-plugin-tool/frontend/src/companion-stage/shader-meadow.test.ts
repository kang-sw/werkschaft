import test from 'node:test';
import assert from 'node:assert/strict';
import { generateMeadowInstances, buildCypressMesh, buildGrassBladeMesh, MEADOW_LANE } from './geometry.ts';
import * as meadow from './shader-meadow.ts';

const calls = (source: string, name: string) => source.split(`${name}(`).length - 1;
const main = (source: string) => source.slice(source.indexOf('void main()'));
// The gust functions are scalar GLSL one-liners, so the shipped source itself can be evaluated here.
const wind = (() => {
  const body = [...meadow.MEADOW_WIND_GLSL.matchAll(/float (gustAt|sweepAt)\(float (\w+), float (\w+)\)\{([\s\S]*?)\}/g)]
    .map(([, name, a, b, code]) => `const ${name} = (${a}, ${b}, uTime) => {${code!.replace(/\bfloat /g, 'const ')}};`).join('\n');
  const ss = (a: number, b: number, x: number) => { const t = Math.min(1, Math.max(0, (x - a) / (b - a))); return t * t * (3 - 2 * t); };
  return new Function('ss', 'sin', `${body}\nreturn { gustAt, sweepAt };`)(ss, Math.sin) as Record<'gustAt' | 'sweepAt', (along: number, cross: number, time: number) => number>;
})();
const VERTEX = [meadow.MEADOW_BASE_VERT, meadow.MEADOW_GRASS_VERT, meadow.MEADOW_FLOWER_VERT, meadow.MEADOW_CYPRESS_VERT, meadow.MEADOW_SHADOW_VERT];

test('terrain hits are closed-form: the only loops walk the folds and the two rows of a woodland belt or a grass sward', () => {
  const source = meadow.MEADOW_BASE_FRAG.slice(meadow.MEADOW_BASE_FRAG.indexOf('flat in vec4 pView'));
  const bounds = [...source.matchAll(/for \(int \w+ = 0; \w+ < (\d+);/g)].map(match => Number(match[1]));
  assert.deepEqual(bounds.sort((a, b) => a - b), [2, 2, 7]);
  // Micro-detail is single-octave noise blended by footprint, never a fractal sum.
  assert.equal(calls(source, 'fbm3') + calls(source, 'fbm4'), 0);
  assert.match(source, /float grain\(vec2 p, float cell\)\{\s*float lod = log2\(cell\)/);
});

test('drawn blades never fall below their pixels and cost one hash per row', () => {
  const source = meadow.MEADOW_BASE_FRAG;
  const clamp = source.match(/vec2 bladeCell\(float px\)\{ return max\(vec2\([\d., ]+\), vec2\(([\d.]+), ([\d.]+)\) \* px\); \}/);
  assert.ok(clamp, 'blade cells are clamped to the pixel footprint');
  assert.ok(Number(clamp[1]) >= 2.5 && Number(clamp[2]) >= 5, 'a cell spans enough pixels to antialias its blade');
  const sward = source.slice(source.indexOf('vec2 sward('), source.indexOf('float fringe('));
  assert.equal(calls(sward, 'hash21'), 1);
  assert.equal(calls(sward, 'vn') + calls(sward, 'texture'), 0);
  assert.match(sward, /edge\([^;]+, px\);/);
  // One sward for the knoll, one for the near folds, which hands over to the tufts with distance.
  const uses = [...source.matchAll(/= sward\(/g)].length;
  assert.equal(uses, 2);
  assert.match(source, /float close = ss\([\d.]+, [\d.]+, z\);/);
});

test('gusts travel downwind and stop with the clock', () => {
  // Reduced motion holds uTime at 0, so a wind with no other input holds perfectly still.
  assert.equal(calls(meadow.MEADOW_WIND_GLSL, 'vn') + calls(meadow.MEADOW_WIND_GLSL, 'hash21') + calls(meadow.MEADOW_WIND_GLSL, 'texture'), 0);
  assert.deepEqual([...new Set(meadow.MEADOW_WIND_GLSL.match(/\bu[A-Z]\w*/g))], ['uTime']);
  const spots = Array.from({ length: 400 }, (_, i) => [(i * 7.3) % 90, (i * 3.1) % 60] as const);
  for (const field of [wind.gustAt, wind.sweepAt]) {
    const mismatch = (metres: number) => spots.reduce((sum, [a, b]) => sum + Math.abs(field(a + metres, b, 10.5) - field(a, b, 10)), 0) / spots.length;
    assert.ok(mismatch(0) > 0.05, 'the wind moves');
    const best = Array.from({ length: 17 }, (_, i) => i - 8).sort((a, b) => mismatch(a) - mismatch(b))[0]!;
    assert.ok(best > 0, `the pattern reappears ${best} m downwind half a second later`);
    for (const [a, b] of spots) assert.ok(field(a, b, 10) >= 0 && field(a, b, 10) <= 1);
  }
});

test('drawn blades, standing blades and crowns answer the same wind and stay rooted', () => {
  assert.ok(main(meadow.MEADOW_GRASS_VERT).includes('gustAt(along, xz.x)'));
  assert.ok(main(meadow.MEADOW_BASE_FRAG).includes('gustAt(along, at.x)'));
  assert.ok(main(meadow.MEADOW_CYPRESS_VERT).includes('sweepAt(along, windAcross(aInst.xy))'));
  assert.ok(meadow.MEADOW_BASE_FRAG.includes('sweepAt(along, windAcross(vec2(X, z)))'));
  // Both displacements vanish at height zero.
  assert.match(meadow.MEADOW_BASE_FRAG, /float x = q\.x \+ [\d.]+ \* n - h \* \([^;]*sway/);
  assert.match(meadow.MEADOW_CYPRESS_VERT, /WIND \* \(bow \* t \* t \* aInst\.z\)/);
});

test('wind waves pass over snow, gravel and scrub without moving them and soften in dull light', () => {
  const breeze = meadow.MEADOW_BASE_FRAG.match(/float breeze = ([^;]+);/)?.[1] ?? '';
  for (const still of ['(1.0 - snow)', '(1.0 - lane)', 'scrub)', 'uAtmosphereExt.y)', 'uMisc.y)']) assert.ok(breeze.includes(still), still);
  // The snow line itself is settled before the wave and never reads the gust.
  const valley = meadow.MEADOW_BASE_FRAG.slice(meadow.MEADOW_BASE_FRAG.indexOf('vec3 valley('));
  assert.ok(valley.indexOf('snow = max(snow') < valley.indexOf('float breeze'));
  for (const line of valley.match(/float (?:drift|snow) = [^;]+;/g) ?? []) assert.doesNotMatch(line, /gust|sweep|breeze|uTime/);
});

test('season and light colours resolve per vertex and reach terrain fragments flat', () => {
  assert.equal(calls(meadow.MEADOW_BASE_FRAG, 'meadowPalette'), 0);
  assert.ok(main(meadow.MEADOW_BASE_VERT).includes('meadowPalette();'));
  const flat = (source: string, direction: string) => [...source.matchAll(new RegExp(`flat ${direction} (vec\\d \\w+);`, 'g'))].map(match => match[1]);
  assert.ok(flat(meadow.MEADOW_BASE_VERT, 'out').length > 10);
  assert.deepEqual(flat(meadow.MEADOW_BASE_VERT, 'out'), flat(meadow.MEADOW_BASE_FRAG, 'in'));
});

test('instanced fragments only tone-map colour lit in their vertices', () => {
  for (const source of [meadow.MEADOW_GRASS_FRAG, meadow.MEADOW_CYPRESS_FRAG, meadow.MEADOW_FLOWER_FRAG]) {
    assert.equal(main(source).trim(), 'void main(){ outColor = finish(vColor); }');
  }
});

test('every meadow pass stands on the same analytic terrain', () => {
  for (const source of [meadow.MEADOW_BASE_FRAG, ...VERTEX]) assert.ok(source.includes(meadow.MEADOW_TERR_GLSL));
});

test('blades dissolve into the ground colour the knoll draws', () => {
  const body = main(meadow.MEADOW_GRASS_VERT);
  const terrain = main(meadow.MEADOW_BASE_FRAG);
  assert.ok(terrain.includes('at = vec2(tk * z, z);') && terrain.includes('knollCol(at)'));
  assert.ok(body.includes('vec3 root = knollCol(xz);'));
  assert.match(body, /mix\(col, root, max\(melt,/);
  assert.match(body, /bladeH = aInstPos\.z .*\(1\.0 - melt\)/);
});

test('clear winter keeps the hills visible: drifts stay in the creases, snowfall alone covers', () => {
  const source = meadow.MEADOW_BASE_FRAG;
  assert.match(source, /hollow = max\(hollow, fold \* ss\(0\.0, [\d.]+, r\)\)/);
  assert.match(source, /float snow = pSeason\.x \* max\([\d.]+ \* ss\([\d.]+, [\d.]+, drift\)/);
  assert.match(source, /float drift = hollow \+/);
  assert.match(source, /snow = max\(snow, pSeason\.y \*/);
  assert.match(meadow.MEADOW_PALETTE_GLSL, /pSeason = vec4\(cold, ss\(0\.70, 0\.80, uWeatherEnv\.y\)/);
});

test('grass stays below its previous triangle budget and the groves have their own', () => {
  const field = generateMeadowInstances();
  assert.ok(field.grassN * buildGrassBladeMesh().triCount <= 6800 * 5);
  // Opaque, depth-tested and lit per vertex: 0.06 ms per steady frame for the whole stage.
  const groves = field.treeN * (buildCypressMesh().triCount + 2);
  assert.ok(groves <= 30_000, `${groves} grove triangles`);
  for (let i = 0; i < field.grassN; i++) assert.ok(field.gPos[i * 4 + 1]! <= 14);
});

test('cypress groves line the lane without bald gaps, standing on it or standing alone', () => {
  const field = generateMeadowInstances();
  let trees = 0;
  const stems: [number, number][] = [];
  for (let i = 0; i < field.treeN; i++) {
    if (field.tVar[i * 4 + 2]) continue;
    trees++;
    const x = field.tPos[i * 4]!, z = field.tPos[i * 4 + 1]!;
    stems.push([x, z]);
    let nearest = Infinity;
    for (let lane = 55; lane < 160; lane += 0.05) {
      const d = lane - MEADOW_LANE.z;
      nearest = Math.min(nearest, Math.hypot(x - (MEADOW_LANE.x + d * d * (MEADOW_LANE.bend + MEADOW_LANE.twist * d)), z - lane));
    }
    assert.ok(nearest > 2 && nearest < 4, `tree ${i} stands ${nearest.toFixed(2)} m from the lane`);
  }
  assert.ok(trees >= 60 && trees <= 100, `${trees} cypresses`);
  for (const [x, z] of stems) {
    const neighbour = Math.min(...stems.map(s => Math.hypot(s[0] - x, s[1] - z)).filter(d => d > 0));
    assert.ok(neighbour < 7.5, `lonely cypress at ${x.toFixed(1)}, ${z.toFixed(1)}: ${neighbour.toFixed(1)} m`);
  }
});

test('hedgerows are ragged masses: heights vary and neighbours overlap', () => {
  const field = generateMeadowInstances();
  const shrubs = Array.from({ length: field.treeN }, (_, i) => i).filter(i => field.tVar[i * 4 + 2]);
  const heights = shrubs.map(i => field.tPos[i * 4 + 2]!);
  assert.ok(Math.max(...heights) > 2.5 * Math.min(...heights));
  const touching = shrubs.filter(i => shrubs.some(j => j !== i
    && Math.hypot(field.tPos[i * 4]! - field.tPos[j * 4]!, field.tPos[i * 4 + 1]! - field.tPos[j * 4 + 1]!)
      < field.tPos[i * 4 + 3]! + field.tPos[j * 4 + 3]!));
  assert.ok(touching.length > 0.6 * shrubs.length, `${touching.length} of ${shrubs.length} shrubs touch another`);
});

test('the far ridges carry woodland belts, not lone trees', () => {
  const body = main(meadow.MEADOW_BASE_FRAG);
  assert.equal(calls(body, 'woods'), 6);
  assert.ok(!meadow.MEADOW_BASE_FRAG.includes('PINE'));
});
