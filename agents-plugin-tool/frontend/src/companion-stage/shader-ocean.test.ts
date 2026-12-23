import assert from "node:assert/strict";
import test from "node:test";
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from "./sky-adapter.ts";
import {
  FRAG_OCEAN, OCEAN_CREST_MEAN, OCEAN_MARCH_STEPS, OCEAN_SWELL_GAIN, OCEAN_SWELLS, OCEAN_WAVES,
} from "./shader-ocean.ts";
import { FRAG_OCEAN as fromSky } from "./shader-sky.ts";

const shared = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS;
const body = FRAG_OCEAN.slice(shared.length).replace(/\/\/[^\n]*/g, "");
const functionBody = (name: string) => {
  const start = body.search(new RegExp(`^\\w+ ${name}\\(`, "m"));
  assert.ok(start >= 0, name);
  return body.slice(start, body.indexOf("\n}\n", start));
};

test("the renderer's import path serves the ocean shader", () => {
  assert.equal(fromSky, FRAG_OCEAN);
});

test("the ocean keeps the shared sky contract and adds no uniforms or samplers", () => {
  assert.ok(FRAG_OCEAN.startsWith(shared));
  assert.doesNotMatch(body, /\buniform\b|\bsampler\w*\b|\btexture\w*\s*\(/);
  // The shared samplers already grade the sky; a second pass would double it.
  assert.doesNotMatch(body, /\bskyGrade\s*\(/);
  for (const name of ["skyRadiance", "cloudLayerSample", "sampleCloudShadow", "stageHaze", "stageWeather", "stageSunDir", "stageMoonDir", "sampleStageSkyLinear"]) {
    assert.match(shared, new RegExp(`\\b${name}\\s*\\(`), `${name} is declared by the shared header`);
    assert.match(body, new RegExp(`\\b${name}\\s*\\(`), `${name} is used by the ocean`);
  }
  for (const name of ["uWindVec", "uWeatherEnv", "uAtmosphereExt", "uCloudDeckEnabled"]) assert.match(shared, new RegExp(`uniform[^;]*\\b${name}\\b`), name);
});

test("wave trains run from long swell to ripple and spread around the wind", () => {
  for (let i = 1; i < OCEAN_WAVES.length; i++) assert.ok(OCEAN_WAVES[i]!.length < OCEAN_WAVES[i - 1]!.length, `train ${i}`);
  for (const { length, steepness } of OCEAN_WAVES) assert.ok(length > 0 && steepness > 0 && steepness < 0.44, "below the breaking limit");
  const swells = OCEAN_WAVES.slice(0, OCEAN_SWELLS).map(w => w.heading);
  assert.ok(Math.min(...swells) < 0 && Math.max(...swells) > 0, "swells cross");
  // Every swell rolls towards the camera, so no train reads as running backwards.
  assert.ok(swells.every(a => Math.abs(a) < Math.PI / 2));
});

test("the crest profile averages to sea level", () => {
  let sum = 0;
  const n = 4096;
  for (let i = 0; i < n; i++) sum += Math.exp(Math.sin(2 * Math.PI * i / n) - 1);
  assert.ok(Math.abs(sum / n - OCEAN_CREST_MEAN) < 1e-3, String(sum / n));
});

test("the highest possible storm crest stays under the lowest eye height", () => {
  const eye = body.match(/vec3 ro = vec3\(0\.0, mix\(([\d.]+), ([\d.]+), elev\)/);
  assert.ok(eye, "eye height");
  const low = Number(eye[1]), high = Number(eye[2]);
  assert.ok(high > low, "scrolling up raises the eye");
  const amplitude = OCEAN_WAVES.slice(0, OCEAN_SWELLS).reduce((sum, w) => sum + w.steepness * w.length / (2 * Math.PI), 0);
  assert.ok(OCEAN_SWELL_GAIN[1] > OCEAN_SWELL_GAIN[0], "wind raises the swell");
  // The settling towards the horizon may only lower the swell, never lift it past this bound.
  const settle = functionBody("sea").match(/float swellGain = mix\([^)]*\) \* mix\(([\d.]+), ([\d.]+), ss\([^)]*-ry\)\)/);
  assert.ok(settle, "horizon settling");
  assert.ok(Number(settle[1]) < Number(settle[2]) && Number(settle[2]) <= 1);
  // The slab march starts at this height, so an eye inside it would clip the near sea.
  const crest = amplitude * OCEAN_SWELL_GAIN[1] * (1 - OCEAN_CREST_MEAN);
  assert.ok(crest < low * 0.75, `crest ${crest} eye ${low}`);
});

test("every loop has a small constant bound", () => {
  const loops = [...body.matchAll(/\bfor\s*\(([^)]*)\)/g)].map(m => m[1]!);
  assert.ok(loops.length > 0);
  for (const head of loops) {
    const bound = head.match(/^int (\w) = 0; \1 < (\d+); \1\+\+$/);
    assert.ok(bound, head);
    assert.ok(Number(bound[2]) <= OCEAN_MARCH_STEPS, head);
  }
  assert.doesNotMatch(body, /\bwhile\b|\bdo\s*\{/);
});

test("the march drops wave trains a pixel cannot resolve", () => {
  assert.match(functionBody("sea"), /amp\[i\] = GROUP\[i\]\.w \* swellGain \* resolved\(/);
  assert.match(functionBody("surface"), /if \(fade <= 0\.0\) continue;/);
  // What the slope loop drops has to come back as glitter width, or the far sea would strobe.
  assert.match(functionBody("surface"), /var \+= s2 \*/);
});

test("time only moves waves and foam, so a frozen clock draws the same sea", () => {
  assert.doesNotMatch(body, /gl_FragCoord|\bhash21\b|\buDpr\b/, "no per-frame or per-pixel noise in the sea");
  // Drift must stay continuous: quantized or wrapped time would step the surface.
  assert.doesNotMatch(body, /(?:floor|fract|mod|step)\s*\([^;]*\buTime\b/);
  assert.match(functionBody("swell"), /WAVE\[i\]\.z \* uTime/);
});

test("generated constants are finite GLSL floats", () => {
  for (const name of ["WAVE", "GROUP"]) {
    const table = body.match(new RegExp(`const vec4 ${name}\\[(\\d+)\\] = vec4\\[\\1\\]\\((.*)\\);`));
    assert.ok(table, name);
    assert.equal(Number(table[1]), OCEAN_WAVES.length);
    const numbers = table[2]!.match(/-?[\w.]+(?=[,)])/g)!;
    assert.equal(numbers.length, OCEAN_WAVES.length * 4);
    for (const n of numbers) assert.match(n, /^-?\d+\.\d+$/);
  }
});
