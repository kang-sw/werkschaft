import assert from "node:assert/strict";
import test from "node:test";
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, STAGE_WEATHER_UNIFORMS } from "./sky-adapter.ts";
import { GL3_COMMON_HEADER, GL3_FRAG_HELPERS } from "./shader-common.ts";
import {
  avenueX, buildCityBlockMesh, buildCityDomeMesh, CITY_AVENUE, CITY_CAMERA, CITY_DOME, CITY_ROWS, CITY_SHORE, CITY_STYLE,
  generateCityInstances,
} from "./geometry-city.ts";
import {
  CITY_BASE_FRAG, CITY_BLDG_FRAG, CITY_BLDG_VERT, CITY_DOME_FRAG, CITY_DOME_VERT, CITY_LIGHT_FRAG, CITY_LIGHT_VERT, cityPrecipView,
} from "./shader-city.ts";
import { focalLength, frameHeight } from "./window-geometry.ts";
import type { Frame } from "./renderer.ts";

const shaders = { CITY_BASE_FRAG, CITY_BLDG_FRAG, CITY_BLDG_VERT, CITY_DOME_FRAG, CITY_DOME_VERT, CITY_LIGHT_FRAG, CITY_LIGHT_VERT };
const strip = (glsl: string) => {
  for (const shared of [TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS, GL3_COMMON_HEADER, STAGE_WEATHER_UNIFORMS, GL3_FRAG_HELPERS]) glsl = glsl.replace(shared, "");
  return glsl.replace(/\/\/[^\n]*/g, "");
};
const city = generateCityInstances();
const blocks = Array.from({ length: city.blockN }, (_, i) => {
  const at = (a: Float32Array, k: number) => a[i * 4 + k]!;
  return {
    x: at(city.pos, 0), y: at(city.pos, 1), z: at(city.pos, 2), h: at(city.pos, 3),
    w: at(city.dims, 0), d: at(city.dims, 1), seed: at(city.dims, 2), style: at(city.dims, 3),
    yaw: at(city.form, 0), chamfer: at(city.form, 1), slant: at(city.form, 2), canopy: at(city.form, 3),
  };
});
const onGround = blocks.filter(b => b.y === 0 && b.style !== CITY_STYLE.pavement);
const corners = (b: typeof blocks[number]) => ([[-1, -1], [1, -1], [1, 1], [-1, 1]] as const).map(([sx, sz]) => {
  // A chamfered corner is cut back along both sides, so its outermost points sit that much further in.
  const lx = sx * (b.w - b.chamfer) / 2, lz = sz * (b.d - b.chamfer) / 2, c = Math.cos(b.yaw), s = Math.sin(b.yaw);
  return [b.x + lx * c + lz * s, b.z - lx * s + lz * c] as const;
});

test("city shaders keep the stage's uniform contract", () => {
  for (const [name, glsl] of Object.entries(shaders)) {
    assert.ok(glsl.startsWith("#version 300 es"), name);
    assert.doesNotMatch(strip(glsl), /\buniform\b|\bsampler\w*\b|\btexture\w*\s*\(/, `${name} adds no inputs of its own`);
    const declared = [...glsl.matchAll(/^\s*uniform\s+\w+\s+(\w+)\s*;/gm)].map(m => m[1]!);
    assert.equal(new Set(declared).size, declared.length, `${name} declares each uniform once`);
  }
  // The baked sky is sampled by the background pass alone; everything else uses the environment uniforms.
  assert.match(strip(CITY_BASE_FRAG), /\bsampleStageSkyLinear\s*\(/);
  for (const [name, glsl] of Object.entries(shaders)) if (glsl !== CITY_BASE_FRAG) assert.doesNotMatch(glsl, /\bsampler/, name);
});

test("every stage a pass writes is read back under the same name and type", () => {
  for (const [vert, frag] of [[CITY_BLDG_VERT, CITY_BLDG_FRAG], [CITY_DOME_VERT, CITY_DOME_FRAG], [CITY_LIGHT_VERT, CITY_LIGHT_FRAG]] as const) {
    const names = (glsl: string, way: string) => [...glsl.matchAll(new RegExp(`^(flat )?${way} (\\w+) (v\\w+);`, "gm"))].map(m => m[0].replace(` ${way} `, " ").replace(new RegExp(`^${way} `), "")).sort();
    assert.ok(names(vert, "out").length > 0);
    assert.deepEqual(names(vert, "out"), names(frag, "in"));
  }
});

test("attribute slots match the buffers the renderer hands over", () => {
  const slots = (glsl: string) => [...glsl.matchAll(/layout\(location = (\d+)\) in (\w+) (\w+);/g)].map(m => [Number(m[1]), m[2]]);
  assert.deepEqual(slots(CITY_BLDG_VERT), [[0, "vec4"], [1, "vec3"], [2, "vec4"], [3, "vec4"], [4, "vec4"], [5, "vec4"], [6, "vec4"]]);
  assert.deepEqual(slots(CITY_DOME_VERT), [[0, "vec4"], [1, "vec3"], [2, "vec4"]]);
  assert.deepEqual(slots(CITY_LIGHT_VERT), [[0, "vec2"], [1, "vec4"], [2, "vec4"]]);
  for (const buffer of [city.pos, city.dims, city.form, city.plant, city.shade]) assert.equal(buffer.length, city.blockN * 4);
  for (const buffer of [city.lPos, city.lVar]) assert.equal(buffer.length, city.lightN * 4);
});

test("window, louvre and lane patterns are box filtered against the pixel footprint", () => {
  for (const glsl of [CITY_BASE_FRAG, CITY_BLDG_FRAG, CITY_DOME_FRAG]) {
    const body = strip(glsl);
    // A hard edge on a repeating coordinate is what shimmers, so none may be drawn outside stripe().
    assert.doesNotMatch(body, /\bstep\s*\(\s*[\d.]+\s*,\s*fract\s*\((?:st|vFace|cell|p\.|vWorld)/);
    for (const [call] of body.matchAll(/\bstripe\((?!float)[^;]*/g)) assert.match(call, /px|\bw\.[xy]|fwidth|dist/, call);
  }
  const walls = strip(CITY_BLDG_FRAG);
  assert.match(walls, /vec2 w = clamp\(fwidth\(st\)/);
  assert.match(walls, /glassX = stripe\(st\.x, w\.x/);
  assert.match(walls, /glassY = stripe\(st\.y, w\.y/);
  // Per-room variation leaves before a room gets as small as a pixel, and lit runs merge into larger ones.
  assert.match(walls, /float sharp = 1\.0 - ss\(/);
  assert.match(strip(CITY_BLDG_VERT), /vec2 level = max\(vec2\(0\.0\), log2\(px/);
});

test("the box filter returns the exact share of a stripe and settles on its mean", () => {
  const sum = (x: number, gap: number) => Math.floor(x) * (1 - gap) + Math.min(Math.max(x - Math.floor(x) - gap / 2, 0), 1 - gap);
  const stripe = (x: number, w: number, gap: number) => Math.min(Math.max((sum(x + w / 2, gap) - sum(x - w / 2, gap)) / w, 0), 1);
  assert.match(CITY_BLDG_FRAG, /return floor\(x\) \* \(1\.0 - gap\) \+ clamp\(fract\(x\) - 0\.5 \* gap, 0\.0, 1\.0 - gap\);/);
  assert.ok(Math.abs(stripe(3.5, 0.01, 0.3) - 1) < 1e-9);
  assert.ok(Math.abs(stripe(3.0, 0.01, 0.3)) < 1e-9);
  for (const w of [0.2, 0.7, 1, 3, 9.5]) {
    let mean = 0;
    for (let i = 0; i < 1000; i++) mean += stripe(i / 1000, w, 0.3) / 1000;
    assert.ok(Math.abs(mean - 0.7) < 1e-3, `width ${w}: ${mean}`);
  }
  for (let i = 0; i < 50; i++) assert.ok(Math.abs(stripe(i * 0.137, 8, 0.3) - 0.7) < 0.05, "far stripes stop moving");
});

test("only lights, steam and water move; a frozen clock draws the same city", () => {
  assert.doesNotMatch(strip(CITY_BLDG_FRAG) + strip(CITY_BLDG_VERT) + strip(CITY_DOME_FRAG) + strip(CITY_DOME_VERT), /\buTime\b/);
  assert.match(strip(CITY_LIGHT_VERT), /\buTime\b/);
  for (const [name, glsl] of Object.entries(shaders)) assert.doesNotMatch(strip(glsl), /\bfor\s*\(|\bwhile\b|\bdo\s*\{/, `${name} has no loops`);
});

test("snow lies in drifts instead of covering every upward surface", () => {
  for (const [name, glsl] of Object.entries({ CITY_BASE_FRAG, CITY_BLDG_FRAG, CITY_DOME_FRAG })) {
    const code = strip(glsl).replace(/vec3 stageSurface\([^)]*\)\s*\{[^}]*\}/, "");
    const calls = [...code.matchAll(/\bstageSurface\(/g)].map(m => {
      let depth = 1, end = m.index + m[0].length;
      while (depth) { const c = code[end++]; depth += c === "(" ? 1 : c === ")" ? -1 : 0; }
      return code.slice(m.index, end);
    });
    assert.ok(calls.length > 0, name);
    for (const call of calls) assert.match(call, /, 0\.0\)$/, `${name}: ${call} would whitewash its surface`);
    assert.match(code, /\blying\(/, `${name} lays its own drifts`);
  }
  // The shader's own rule for how much of a spot is white, run as script.
  const body = CITY_BASE_FRAG.match(/float lying\(float hold, float px\)\{([^}]*)\}/)![1]!.replace(/\bfloat /g, "let ").replaceAll("uWeatherEnv.y", "snow");
  const ss = (a: number, b: number, x: number) => { const t = Math.min(Math.max((x - a) / (b - a), 0), 1); return t * t * (3 - 2 * t); };
  const lying = new Function("ss", "mix", "min", "snow", "hold", "px", body).bind(null, ss, (a: number, b: number, t: number) => a + (b - a) * t, Math.min) as (snow: number, hold: number, px: number) => number;
  assert.equal(lying(0, 1, 0), 0, "a snowless day has none");
  for (const snow of [0.58, 0.94]) {
    assert.ok(lying(snow, 0.15, 0) < 0.2, `blown ground keeps no more than a dusting at ${snow}`);
    assert.ok(lying(snow, 0.95, 0) > 0.85, `sheltered corners fill at ${snow}`);
  }
  assert.ok(lying(0.94, 0.5, 0) > lying(0.58, 0.5, 0), "more snow reaches further out");
});

test("the layout is deterministic, finite and bounded", () => {
  const again = generateCityInstances();
  for (const key of ["pos", "dims", "form", "plant", "shade", "lPos", "lVar"] as const) {
    assert.deepEqual(again[key], city[key], key);
    assert.ok(city[key].every(Number.isFinite), key);
  }
  assert.ok(city.blockN > 800 && city.blockN < 2200, String(city.blockN));
  assert.ok(city.lightN > 200 && city.lightN < 500, String(city.lightN));
  for (const b of blocks) {
    assert.ok(b.w > 0 && b.d > 0 && b.h > 0);
    assert.ok(2 * b.chamfer < Math.min(b.w, b.d), "corner cuts never meet");
    assert.ok(Math.abs(b.slant) < b.h, "a raked crown stays above its own base");
    assert.ok(Math.hypot(b.x, b.z) < CITY_CAMERA.far);
  }
});

test("a tall pinned rail sees blocks and traffic through the bottom of the frame", () => {
  // Intersect the lowest cityRay with the ground at both ends of the scroll.
  const tall = 1150 / frameHeight(240, 1150, true);
  for (const elevation of [0, 1]) {
    const eye = CITY_CAMERA.eye + elevation * CITY_CAMERA.climb;
    const pitch = (CITY_CAMERA.gaze + elevation * CITY_CAMERA.lift) * tall / focalLength;
    const down = 0.5 * tall / focalLength;
    const bottom = eye * (1 - pitch * down) / (pitch + down);
    assert.ok(bottom < 0, "this view reaches behind the eye");
    // Include both sides of the junction with the original downtown. Allow
    // a cross street with pavements and setbacks between the footprints.
    const lots = onGround.filter(b => Math.abs(b.x) < 6);
    for (let z = bottom; z < CITY_ROWS[0]![0]; z += 1) {
      assert.ok(lots.some(b => Math.abs(b.z - z) <= b.d / 2 + 2.5), `no long gap near z=${z}`);
    }
    const lights = new Set<number>();
    for (let i = 0; i < city.lightN; i++) {
      if (city.lPos[4 * i + 2]! <= bottom) lights.add(city.lVar[4 * i]!);
    }
    assert.ok(lights.has(1) && lights.has(2), "both directions of traffic extend below the eye");
  }
});

test("the skyline mixes building types, setbacks, cut corners and raked crowns", () => {
  const { glass, fins, ribbon, punched, retail } = CITY_STYLE;
  for (const style of [glass, fins, ribbon, punched, retail]) assert.ok(blocks.filter(b => b.style === style).length > 30, `style ${style}`);
  const towers = blocks.filter(b => b.style <= punched);
  assert.ok(towers.filter(b => b.chamfer > 0.1).length > 30, "cut corners");
  assert.ok(towers.filter(b => b.y > 0.5).length > 30, "setbacks");
  assert.ok(towers.filter(b => b.slant > 0.1).length > 5, "raked crowns");
  assert.ok(new Set(towers.map(b => b.h.toFixed(1))).size > 80, "heights vary");
  const tops = towers.map(b => b.y + b.h);
  assert.ok(Math.max(...tops) > CITY_CAMERA.eye + 4, "tall towers break the horizon");
});

test("no building stands in the avenue, the harbour or the rotunda", () => {
  for (const b of onGround) {
    for (const [x, z] of corners(b)) {
      const reach = CITY_AVENUE.half - 0.1;
      if (z < CITY_ROWS.at(-1)![1]) assert.ok(Math.abs(x - avenueX(z)) > reach, `(${x.toFixed(1)}, ${z.toFixed(1)}) leaves the avenue open`);
      assert.ok(z < CITY_SHORE - CITY_AVENUE.lean * x - 4, `(${x.toFixed(1)}, ${z.toFixed(1)}) stays off the water`);
    }
    // Distance from the rotunda's centre to the nearest point of the footprint.
    const c = Math.cos(b.yaw), s = Math.sin(b.yaw), dx = CITY_DOME.x - b.x, dz = CITY_DOME.z - b.z;
    const lx = Math.max(Math.abs(dx * c - dz * s) - b.w / 2, 0), lz = Math.max(Math.abs(dx * s + dz * c) - b.d / 2, 0);
    assert.ok(Math.hypot(lx, lz) > CITY_DOME.base, `block at (${b.x.toFixed(1)}, ${b.z.toFixed(1)}) clears the dome`);
  }
});

test("nothing close to the camera rises into the lens", () => {
  for (const b of blocks) if (Math.hypot(b.x, b.z) < 14) assert.ok(b.y + b.h < CITY_CAMERA.eye - 8, `top ${b.y + b.h}`);
});

test("blocks are drawn nearest first so hidden walls fail the depth test", () => {
  const range = (b: typeof blocks[number]) => Math.hypot(b.x, CITY_CAMERA.eye - b.y - b.h, b.z) - 0.5 * Math.max(b.w, b.d);
  for (let i = 1; i < blocks.length; i++) assert.ok(range(blocks[i]!) >= range(blocks[i - 1]!) - 1e-3, `block ${i}`);
});

test("traffic keeps to its side and steam rises from roofs", () => {
  let white = 0, red = 0, steam = 0;
  for (let i = 0; i < city.lightN; i++) {
    const kind = city.lVar[i * 4]!, lane = city.lPos[i * 4]!;
    assert.ok([0, 1, 2, 3, 4, 5].includes(kind));
    if (kind === 1) { white++; assert.ok(lane < 0 && lane > -CITY_AVENUE.half); }
    if (kind === 2) { red++; assert.ok(lane > 0 && lane < CITY_AVENUE.half); }
    if (kind === 5) { steam++; assert.ok(city.lPos[i * 4 + 1]! > 1, "vents sit on roofs"); }
  }
  assert.ok(white > 40 && red > 40 && steam >= 24);
});

test("block and dome meshes are closed, outward facing and unit normalled", () => {
  for (const { data, idx, triCount } of [buildCityBlockMesh(), buildCityDomeMesh()]) {
    assert.equal(idx.length, triCount * 3);
    const vertex = (i: number) => data.subarray(i * 7, i * 7 + 7);
    for (let i = 0; i < data.length / 7; i++) { const v = vertex(i); assert.ok(Math.abs(Math.hypot(v[4]!, v[5]!, v[6]!) - 1) < 1e-5); }
    assert.ok(idx.every(i => i < data.length / 7));
  }
  // A cut of 0.3 on a unit block: every triangle must wind the same way against its own normal.
  const { data, idx } = buildCityBlockMesh();
  const point = (i: number) => {
    const [x, y, z, axis] = data.subarray(i * 7, i * 7 + 4) as unknown as [number, number, number, number];
    return [x * (1 - 0.3 * (1 - axis)), y, z * (1 - 0.3 * axis)] as const;
  };
  const winding = new Set<number>();
  for (let i = 0; i < idx.length; i += 3) {
    const [a, b, c] = [point(idx[i]!), point(idx[i + 1]!), point(idx[i + 2]!)];
    const u = [b[0] - a[0], b[1] - a[1], b[2] - a[2]] as const, v = [c[0] - a[0], c[1] - a[1], c[2] - a[2]] as const;
    const n = data.subarray(idx[i]! * 7 + 4, idx[i]! * 7 + 7);
    winding.add(Math.sign((u[1] * v[2] - u[2] * v[1]) * n[0]! + (u[2] * v[0] - u[0] * v[2]) * n[1]! + (u[0] * v[1] - u[1] * v[0]) * n[2]!));
  }
  assert.equal(winding.size, 1);
  assert.ok(!winding.has(0));
});

test("scrolling climbs smoothly and rain shares the city's camera", () => {
  const frame = (elev: number) => ({ w: 351, h: 558, dpr: 1.25, win: [281, 446, 0, elev] }) as unknown as Frame;
  let last = cityPrecipView(frame(0));
  assert.deepEqual(last.camera, [0, CITY_CAMERA.eye, 0]);
  assert.deepEqual(last.lens.slice(1), [CITY_CAMERA.near, CITY_CAMERA.far]);
  for (let i = 1; i <= 20; i++) {
    const next = cityPrecipView(frame(i / 20)), climb = next.camera[1] - last.camera[1], tilt = next.lens[0] - last.lens[0];
    assert.ok(climb > 0 && climb < 0.5 && tilt > 0 && tilt < 0.01, `step ${i}`);
    last = next;
  }
});
