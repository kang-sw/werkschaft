import assert from "node:assert/strict";
import test from "node:test";
import { TERRESTRIAL_SKY_HEADER, TERRESTRIAL_SKY_HELPERS } from "./sky-adapter.ts";
import { DECK_CREST, DECK_RELIEF, DECK_STEPS, DECK_SUM, FRAG_CLOUD, PEAK_STEPS, PEAKS } from "./shader-cloud.ts";
import { FRAG_CLOUD as fromSky } from "./shader-sky.ts";

const shared = TERRESTRIAL_SKY_HEADER + TERRESTRIAL_SKY_HELPERS;
const body = FRAG_CLOUD.slice(shared.length).replace(/\/\/[^\n]*/g, "");
const functionBody = (name: string) => {
  const start = body.search(new RegExp(`^\\w+ ${name}\\(`, "m"));
  assert.ok(start >= 0, name);
  return body.slice(start, body.indexOf("\n}\n", start));
};
const numbers = (pattern: RegExp) => {
  const m = body.match(pattern);
  assert.ok(m, String(pattern));
  return m.slice(1).map(Number);
};

test("the renderer's import path serves the cloud shader", () => {
  assert.equal(fromSky, FRAG_CLOUD);
});

test("the cloud stage keeps the shared sky contract and adds no uniforms or samplers", () => {
  assert.ok(FRAG_CLOUD.startsWith(shared));
  assert.doesNotMatch(body, /\buniform\b|\bsampler\w*\b|\btexture\w*\s*\(/);
  for (const name of ["sampleStageSkyLinear", "stageSunDir", "stageWeather", "viewQ", "viewRay", "pxWorld", "finish"]) {
    assert.match(shared, new RegExp(`\\b${name}\\s*\\(`), `${name} is declared by the shared header`);
    assert.match(body, new RegExp(`\\b${name}\\s*\\(`), `${name} is used by the cloud stage`);
  }
  for (const name of ["uKeyDir", "uKeyCol", "uAmb", "uStageFog", "uWeatherEnv", "uAtmosphereExt", "uSeasonTint"]) {
    assert.match(shared, new RegExp(`uniform[^;]*\\b${name}\\b`), `${name} is declared`);
    assert.match(body, new RegExp(`\\b${name}\\b`), `${name} still drives the scene`);
  }
});

test("every loop has a small constant bound", () => {
  const loops = [...body.matchAll(/\bfor\s*\(([^)]*)\)/g)].map(m => m[1]!);
  assert.ok(loops.length > 0);
  for (const head of loops) {
    const bound = head.match(/^int (\w) = 0; \1 < (\d+|oct); \1\+\+$/);
    assert.ok(bound, head);
    if (bound[2] !== "oct") assert.ok(Number(bound[2]) <= Math.max(DECK_STEPS, PEAK_STEPS), head);
  }
  assert.ok(DECK_STEPS <= 16 && PEAK_STEPS <= 24, "the frame budget is spent in these two marches");
  const octaves = [...body.matchAll(/\bcrag\([^;]*?, (\w+), [^,;]*?\)\.?/g)].map(m => m[1]!).filter(v => v !== "int");
  assert.ok(octaves.length >= 2);
  for (const n of octaves) assert.ok(/^\d$/.test(n) && Number(n) <= 6, `crag octaves ${n}`);
  assert.doesNotMatch(body, /\bwhile\b|\bdo\s*\{/);
});

test("the tallest possible crest stays under the lowest eye height", () => {
  const [swell, base, gain, low, open, lobe] = numbers(/return \(([\d.]+) \* s\.x \+ \(([\d.]+) \+ ([\d.]+) \* s\.x\) \* a \+ \(([\d.]+) \+ ([\d.]+) \* a\) \* ([\d.]+) \* b\.x\)/);
  const [soft] = numbers(/sqrt\(s \* s \+ ([\d.]+)\);\s*return vec3\(e,/);
  // swell and heads peak at 1; a lobe peaks at sqrt(1 + soft)
  const sum = swell! + base! + gain! + (low! + open!) * lobe! * Math.sqrt(1 + soft!);
  assert.ok(sum <= DECK_SUM && sum > DECK_SUM - 0.02, `sum ${sum}`);
  assert.match(functionBody("main"), /floor0 = CREST - SUM \* relief;/);

  const [eyeLow, eyeHigh] = numbers(/vec3 ro = vec3\(0\.0, mix\(([\d.]+), ([\d.]+), elev\) - lift/);
  const [storm, fog] = numbers(/float lift = ([\d.]+) \* gloom \+ ([\d.]+) \* clamp\(uAtmosphereExt\.x, 0\.0, 1\.0\);/);
  assert.ok(eyeHigh! > eyeLow!, "scrolling up raises the eye");
  // The deck march starts at this height, so an eye below it would sit inside the cloud.
  assert.ok(eyeLow! - storm! - fog! > DECK_CREST + 0.05, `eye ${eyeLow! - storm! - fog!} crest ${DECK_CREST}`);
  assert.ok(DECK_RELIEF[1] > DECK_RELIEF[0], "storms deepen the relief");
});

test("summits stand in several depth layers and all pierce the deck", () => {
  const depth = PEAKS.map(p => p[1]);
  assert.ok(depth.some(z => z < 15) && depth.some(z => z > 20 && z < 30) && depth.some(z => z > 40));
  for (const [x, z, top, slope] of PEAKS) {
    assert.ok(top > DECK_CREST * 4, `summit at ${x}, ${z}`);
    assert.ok(slope > 0.5 && slope < 2, `flank at ${x}, ${z}`);
    assert.ok(z - 7 > 3, "no summit inside the march's near skip");
  }
  // Summits are unrolled into both the march and the shading pass, in the same order.
  const literals = (name: string) => [...functionBody(name).matchAll(/vec4\(([^)]*)\), vec2\(([^)]*)\)/g)].map(m => `${m[1]}|${m[2]}`);
  const march = literals("peakGap"), shade = literals("peakEnv");
  assert.equal(march.length, PEAKS.length);
  assert.deepEqual(march, shade);
  march.forEach((line, i) => {
    const [peak, axis] = line.split("|").map(v => v.split(", ").map(Number)) as [number[], number[]];
    assert.deepEqual(peak, [...PEAKS[i]!]);
    assert.ok(Math.abs(Math.hypot(...axis) - 1) < 1e-3, "unit face axis");
  });
});

test("cloud heads never reach past the cells that are searched", () => {
  const [jitter] = numbers(/vec2 d = p - c - 0\.5 - ([\d.]+) \* \(vec2\(h,/);
  const [falloff] = numbers(/float k = min\(([\d.]+) \* dot\(d, d\), 1\.0\);/);
  // The nearest unsearched cell centre is 1 away, less half the jitter range.
  assert.ok(1 / Math.sqrt(falloff!) <= 1 - jitter! / 2 + 1e-3, "a head crossing the window would leave a cell seam");
});

test("time only drifts the deck, so a frozen clock draws the same frame", () => {
  assert.doesNotMatch(body, /gl_FragCoord|\buDpr\b/, "no per-pixel dither in the scene");
  // Drift must stay continuous: quantized or wrapped time would step the clouds.
  assert.doesNotMatch(body, /(?:floor|fract|mod|step)\s*\([^;]*\buTime\b/);
  for (const name of ["peakGap", "peakEnv", "crag"]) assert.doesNotMatch(functionBody(name), /\buTime\b/, `${name} stands still`);
  for (const name of ["deck", "deckFine", "deckBulk"]) assert.match(functionBody(name), /vec2 p = q \+ drift\(\);/, `${name} rides the wind`);
});

test("detail finer than a pixel fades out instead of sparkling", () => {
  assert.match(functionBody("crag"), /w = a \* \(1\.0 - ss\([\d.]+, [\d.]+, f \* fp\)\)/);
  assert.match(functionBody("deckFine"), /kc = [\d.]+ \* \(1\.0 - ss\([\d.]+, [\d.]+, fp\)\), kd = [\d.]+ \* \(1\.0 - ss\([\d.]+, [\d.]+, fp\)\)/);
});
