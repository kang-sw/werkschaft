import test from 'node:test';
import assert from 'node:assert/strict';
import { buildBarkMesh, buildFloorMesh, buildFrondMesh, FOREST_CAMERA, FOREST_STANDS, generateForestInstances, trailX } from './geometry-forest.ts';
import * as forest from './shader-forest.ts';

const calls = (source: string, name: string) => source.split(`${name}(`).length - 1;
const main = (source: string) => source.slice(source.indexOf('void main()'));
const constant = (name: string) => Number(forest.FOREST_TERR_GLSL.match(new RegExp(`const float ${name} = ([\\d.]+);`))![1]);
// Scalar GLSL one-liners are valid arithmetic here too, so the shipped source itself is evaluated.
const bank = new Function('sin', `return th => {${forest.FOREST_TERR_GLSL.match(/float bank\(float th\)\{([^}]*)\}/)![1]}};`)(Math.sin) as (th: number) => number;
const VERTEX = [forest.FOREST_BASE_VERT, forest.FOREST_FLOOR_VERT, forest.FOREST_TRUNK_VERT, forest.FOREST_FROND_VERT, forest.FOREST_SHADE_VERT,
  forest.FOREST_SHAFT_VERT, forest.FOREST_MOTE_VERT];

test('the floor is solved, not marched: the only loops walk the stands and their two nearest trees', () => {
  const source = forest.FOREST_BASE_FRAG.slice(forest.FOREST_BASE_FRAG.indexOf('flat in vec4 pView'));
  const bounds = [...source.matchAll(/for \(int \w+ = 0; \w+ < (\d+);/g)].map(match => Number(match[1]));
  assert.deepEqual(bounds.sort((a, b) => a - b), [2, FOREST_STANDS.length]);
  for (const fragment of [source, forest.FOREST_FLOOR_FRAG, forest.FOREST_TRUNK_FRAG, forest.FOREST_FROND_FRAG]) {
    assert.equal(calls(main(fragment), 'fbm3') + calls(main(fragment), 'fbm4'), 0);
    assert.ok(!fragment.includes('gl_FragDepth'), 'writing depth would shade the pixels trunks already cover');
  }
});

test('the closed form lands on the surface every pass is rooted in', () => {
  assert.ok(main(forest.FOREST_BASE_FRAG).includes('m = s.y - bank(s.x);'));
  assert.ok(main(forest.FOREST_BASE_FRAG).includes('float z = 2.0 * eye / (sqrt(m * m + 4.0 * BOWL * eye) - m);'));
  const bowl = constant('BOWL');
  for (const eye of [FOREST_CAMERA.eye, FOREST_CAMERA.eye + FOREST_CAMERA.climb]) for (const th of [-0.7, -0.2, 0, 0.35, 0.7]) for (const y of [-0.5, -0.1, 0.02]) {
    const m = y - bank(th), z = 2 * eye / (Math.sqrt(m * m + 4 * bowl * eye) - m);
    const floor = (bank(th) + bowl * z) * z;
    assert.ok(z > 0 && Math.abs(floor - (eye + y * z)) < 1e-6 * z, `th ${th}, y ${y}: ${z.toFixed(1)} m`);
  }
  for (const source of [...VERTEX, forest.FOREST_FLOOR_FRAG, forest.FOREST_BASE_FRAG]) assert.ok(source.includes(forest.FOREST_TERR_GLSL));
});

test('the modelled wood hands over to the drawn stands without a gap, and those recede into mist', () => {
  assert.equal(FOREST_CAMERA.floor, FOREST_STANDS[0]![0]);
  const distances = FOREST_STANDS.map(stand => stand[0]!);
  assert.deepEqual(distances, [...distances].sort((a, b) => a - b));
  assert.ok(distances.at(-1)! > 78, 'the old forest ended at 78 m');
  const d = generateForestInstances();
  for (let i = 0; i < d.trunkN; i++) assert.ok(d.tPos[i * 4 + 1]! < FOREST_CAMERA.floor);
});

test('the breeze reads place and clock only, so a held clock holds the forest still', () => {
  assert.deepEqual([...new Set(forest.FOREST_WIND_GLSL.match(/\bu[A-Z]\w*/g))], ['uTime']);
  assert.equal(calls(forest.FOREST_WIND_GLSL, 'vn') + calls(forest.FOREST_WIND_GLSL, 'hash21'), 0);
  for (const source of [forest.FOREST_TRUNK_VERT, forest.FOREST_FROND_VERT]) assert.ok(calls(main(source), 'breezeAt') >= 1);
  // Trunks are still at the root and fronds where they leave the stem.
  assert.match(forest.FOREST_TRUNK_VERT, /WIND \* \([\d.]+ \* t \* t \*/);
  assert.match(forest.FOREST_FROND_VERT, /WIND \* \(L \* u \* u \*/);
});

test('twig hashes take per-spray constants: an interpolated seed flickers across whole boughs', () => {
  assert.match(forest.FOREST_FROND_VERT, /flat out vec2 vKind;/);
  assert.match(forest.FOREST_FROND_FRAG, /flat in vec2 vKind;/);
  const hashes = [...main(forest.FOREST_FROND_FRAG).matchAll(/hash21\(([^;]+)\);/g)].map(match => match[1]!);
  assert.equal(hashes.length, 1);
  assert.doesNotMatch(hashes[0]!, /vUv/);
  assert.match(hashes[0]!, /id \+ 0\.5, 61\.0 \* vKind\.x/);
  // Twigs melt into a soft mass before they are too fine to draw.
  assert.match(forest.FOREST_FROND_FRAG, /clear = ss\([\d.]+, [\d.]+, pxTwig\)/);
});

test('season and light colours resolve per vertex and reach fragments flat', () => {
  const flat = (source: string, direction: string) => [...source.matchAll(new RegExp(`flat ${direction} (vec\\d p\\w+);`, 'g'))].map(match => match[1]);
  for (const [vertex, fragment] of [[forest.FOREST_BASE_VERT, forest.FOREST_BASE_FRAG], [forest.FOREST_FLOOR_VERT, forest.FOREST_FLOOR_FRAG],
    [forest.FOREST_TRUNK_VERT, forest.FOREST_TRUNK_FRAG], [forest.FOREST_SHAFT_VERT, forest.FOREST_SHAFT_FRAG]] as const) {
    assert.ok(main(vertex).includes('forestPalette();'));
    assert.equal(calls(fragment, 'forestPalette'), 0);
    assert.ok(flat(vertex, 'out').length >= 8);
    assert.deepEqual(flat(vertex, 'out'), flat(fragment, 'in'));
  }
});

test('everything that recedes sinks into the same mist', () => {
  for (const source of [forest.FOREST_BASE_FRAG, forest.FOREST_FLOOR_FRAG, forest.FOREST_TRUNK_FRAG, forest.FOREST_FROND_VERT]) {
    assert.ok(source.includes(forest.FOREST_AIR_GLSL));
    assert.ok(calls(main(source), 'mistAt') >= 1 && calls(main(source), 'mistBy') >= 1);
  }
});

test('fireflies belong to mild nights: snow and heavy rain put them to sleep', () => {
  const awake = forest.FOREST_MOTE_VERT.match(/float awake = ([^;]+);/)?.[1] ?? '';
  assert.ok(awake.includes('uWeatherEnv.y') && awake.includes('uWeatherEnv.z'));
  assert.match(forest.FOREST_MOTE_VERT, /float glow = mix\([^;]+\* awake, night\);/);
});

test('stems draw nearest first and foliage farthest first, identically every time', () => {
  const d = generateForestInstances();
  for (let i = 1; i < d.trunkN; i++) assert.ok(d.tPos[i * 4 + 1]! >= d.tPos[i * 4 - 3]!);
  const depth = (i: number) => {
    const reach = 0.55 * d.fPos[i * 4 + 3]!, yaw = d.fShape[i * 4]!;
    return Math.hypot(d.fPos[i * 4]! + reach * Math.sin(yaw), d.fPos[i * 4 + 2]! + reach * Math.cos(yaw));
  };
  for (let i = 1; i < d.frondN; i++) assert.ok(depth(i) <= depth(i - 1) + 1e-4, `frond ${i}`);
  assert.deepEqual(generateForestInstances(), d);
});

test('no trunk stands on the trail or inside another', () => {
  const d = generateForestInstances();
  const trees = Array.from({ length: d.trunkN }, (_, i) => i).filter(i => !d.tVar[i * 4 + 2] && d.tPos[i * 4 + 3]! > 0.3)
    .map(i => ({ x: d.tPos[i * 4]!, z: d.tPos[i * 4 + 1]!, r: d.tPos[i * 4 + 3]! }));
  assert.ok(trees.length >= 18, `${trees.length} old trees`);
  for (const a of trees) {
    assert.ok(Math.abs(a.x - trailX(a.z)) > 1.2 + a.r, `tree at ${a.x.toFixed(1)}, ${a.z.toFixed(1)} blocks the trail`);
    for (const b of trees) if (a !== b) assert.ok(Math.hypot(a.x - b.x, a.z - b.z) > 1.4 * (a.r + b.r));
  }
});

test('boulders end in a crown, never in a table top', () => {
  const source = forest.FOREST_TRUNK_VERT;
  // Height and girth come from one angle; pairing sin with another girth curve is what flattened them.
  assert.ok(main(source).includes('boulder(vec3(out_.x * cos(up), sin(up), out_.y * cos(up)), aVar.x, n)'));
  const [low, high] = source.match(/up = mix\((-?[\d.]+), ([\d.]+), b\)/)!.slice(1).map(Number) as [number, number];
  const [near, far] = source.match(/\/ mix\(([\d.]+), ([\d.]+), fract\(a \* 23\.71\)\)/)!.slice(1).map(Number) as [number, number];
  assert.ok(high < 1.05, 'a plane close to level would cut the crown flat');
  const fract = (v: number) => v - Math.floor(v);
  for (let shape = 0; shape < 40; shape++) {
    const planes = Array.from({ length: 7 }, (_, i) => {
      const a = fract(Math.sin(shape * 12.99 + i * 78.23) * 43758.55), az = 2.4 * i + 1.6 * a, up = low + (high - low) * fract(a * 57.31), c = near + (far - near) * fract(a * 23.71);
      return [Math.cos(az) * Math.cos(up) / c, Math.sin(up) / c, Math.sin(az) * Math.cos(up) / c];
    });
    const reach = (d: number[]) => (1 + planes.reduce((sum, m) => sum + Math.max(d[0]! * m[0]! + d[1]! * m[1]! + d[2]! * m[2]!, 0) ** 8, 0)) ** -0.125;
    const top = reach([0, 1, 0]);
    let shoulder = 0;
    for (let k = 0; k < 16; k++) shoulder += Math.SQRT1_2 * reach([Math.SQRT1_2 * Math.cos(k * Math.PI / 8), Math.SQRT1_2, Math.SQRT1_2 * Math.sin(k * Math.PI / 8)]) / 16;
    assert.ok(shoulder < 0.86 * top, `shape ${shape}: shoulder ${shoulder.toFixed(2)} under a crown of ${top.toFixed(2)}`);
  }
});

test('boulders differ in height and build and leave the trail open', () => {
  const d = generateForestInstances();
  const rocks = Array.from({ length: d.trunkN }, (_, i) => i).filter(i => d.tVar[i * 4 + 2]).map(i => [...d.tPos.slice(i * 4, i * 4 + 4), d.tVar[i * 4]!]);
  assert.ok(rocks.length >= 16);
  assert.equal(new Set(rocks.map(rock => rock[4]!.toFixed(3))).size, rocks.length, 'every boulder has its own shape');
  const heights = rocks.map(rock => rock[2]!), build = rocks.map(rock => rock[2]! / rock[3]!);
  assert.ok(Math.max(...heights) > 5 * Math.min(...heights));
  assert.ok(Math.max(...build) - Math.min(...build) > 0.3);
  for (const [x, z] of rocks) assert.ok(Math.abs(x! - trailX(z!)) > 0.6, `boulder at ${x!.toFixed(1)}, ${z!.toFixed(1)} blocks the trail`);
});

test('snow and shade never step where two twigs touch', () => {
  const source = main(forest.FOREST_FROND_FRAG), colour = source.slice(source.indexOf('float apart'));
  assert.match(colour, /apart = clamp\(\(1\.0 - t\) \* [\d.]+ \* pxTwig, 0\.0, 1\.0\), tint = \(own - 0\.5\) \* apart;/);
  const after = colour.slice(colour.indexOf(';') + 1);
  assert.doesNotMatch(after, /\bown\b/, 'a raw twig hash steps from pixel to pixel');
  assert.match(after, /mix\(a, k, apart\)/);
});

test('the wood keeps to its triangle budget', () => {
  const d = generateForestInstances();
  const foliage = d.frondN * buildFrondMesh().triCount, stems = d.trunkN * buildBarkMesh().triCount, floor = buildFloorMesh().triCount;
  assert.ok(foliage <= 56_000, `${foliage} foliage triangles`);
  assert.ok(stems + floor <= 14_000, `${stems + floor} solid triangles`);
});
