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
const clamp = (v: number, lo: number, hi: number) => Math.min(Math.max(v, lo), hi);
// Runs a one-argument scalar GLSL helper as JavaScript, so its maths is tested, not its spelling.
const scalar = (name: string) => {
  const line = body.match(new RegExp(`^float ${name}\\(float (\\w+)\\)\\{ (.*) \\}$`, "m"));
  assert.ok(line, name);
  const run = new Function(line[1]!, "clamp", "pow", "max", line[2]!.replace(/\bfloat /g, "const "));
  return (v: number) => run(v, clamp, Math.pow, Math.max) as number;
};

test("the renderer's import path serves the cloud shader", () => {
  assert.equal(fromSky, FRAG_CLOUD);
});

test("the cloud stage keeps the shared sky contract and adds no uniforms or samplers", () => {
  assert.ok(FRAG_CLOUD.startsWith(shared));
  assert.doesNotMatch(body, /\buniform\b|\bsampler\w*\b|\btexture\w*\s*\(/);
  for (const name of ["cloudSkyGradient", "stageSunDir", "stageWeather", "viewQ", "viewRay", "pxWorld", "finish"]) {
    assert.match(shared, new RegExp(`\\b${name}\\s*\\(`), `${name} is declared by the shared header`);
    assert.match(body, new RegExp(`\\b${name}\\s*\\(`), `${name} is used by the cloud stage`);
  }
  for (const name of ["uKeyDir", "uKeyCol", "uAmb", "uStageFog", "uWeatherEnv", "uAtmosphereExt", "uSeasonTint"]) {
    assert.match(shared, new RegExp(`uniform[^;]*\\b${name}\\b`), `${name} is declared`);
    assert.match(body, new RegExp(`\\b${name}\\b`), `${name} still drives the scene`);
  }
});

test("the shared cirrus is drawn on the sky only, never into the haze over rock and cloud", () => {
  assert.match(shared, /vec4 cloudLayerSample\(int i, float az, float el\)/);
  assert.match(functionBody("highCirrus"), /cloudLayerSample\(0, atan\(rd\.x, rd\.z\), asin\(min\(rd\.y, 1\.0\)\)\)/);
  assert.match(functionBody("highCirrus"), /if \(uCloudsEnabled < 0\.5 \|\| rd\.y <= 0\.0\) return behind;/);
  const main = functionBody("main");
  assert.equal(main.match(/\bhighCirrus\(/g)?.length, 1);
  assert.match(main, /vec3 bg = highCirrus\(rd, sky\);/);
  // `sky` doubles as the haze colour, so it must come from the cirrus-free gradient.
  assert.match(main, /vec3 sky = clearSky\(/);
  assert.doesNotMatch(functionBody("clearSky"), /cloudLayer|highCirrus/);
  assert.doesNotMatch(body, /\bsampleStageSky\w*\b|\buCloudLayer\w*\b/);
});

test("every loop has a small constant bound", () => {
  const loops = [...body.matchAll(/\bfor\s*\(([^)]*)\)/g)].map(m => m[1]!);
  assert.ok(loops.length > 0);
  for (const head of loops) {
    const bound = head.match(/^int (\w) = 0; \1 < (\d+|oct); \1\+\+$/);
    assert.ok(bound, head);
    if (bound[2] !== "oct") assert.ok(Number(bound[2]) <= Math.max(DECK_STEPS, PEAK_STEPS), head);
  }
  assert.ok(DECK_STEPS <= 32 && PEAK_STEPS <= 20, "the frame budget is spent in these two marches");
  const octaves = [...body.matchAll(/\bcrag\([^;]*?, (\w+), [^,;]*?\)\.?/g)].map(m => m[1]!).filter(v => v !== "int");
  assert.ok(octaves.length >= 2);
  for (const n of octaves) assert.ok(/^\d$/.test(n) && Number(n) <= 6, `crag octaves ${n}`);
  assert.doesNotMatch(body, /\bwhile\b|\bdo\s*\{/);
});

test("the tallest possible crest stays under the lowest eye height", () => {
  const [swell, base, gain, low, open] = numbers(/float h = ([\d.]+) \* s\.x \+ \(([\d.]+) \+ ([\d.]+) \* s\.x\) \* a\.x \+ mid \* \(([\d.]+) \+ ([\d.]+) \* a\.x\) \* b\.x;/);
  const [curl, curlOpen] = numbers(/h \+= fine \* \(([\d.]+) \+ ([\d.]+) \* b\.x\) \* tuft\(/);
  // every wave peaks at 1, and so do the two distance fades
  const sum = swell! + base! + gain! + low! + open! + curl! + curlOpen!;
  assert.ok(sum <= DECK_SUM + 1e-9 && sum > DECK_SUM - 0.02, `sum ${sum}`);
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

test("vapour gathers exactly the density it passes through", () => {
  const rho = scalar("rhoOf"), gather = scalar("gather"), ungather = scalar("ungather");
  assert.equal(rho(-0.5), 0);
  let sum = 0;
  for (let i = 0; i < 3000; i++) {
    const u = i / 1000;
    if (i % 100 === 0) {
      assert.ok(Math.abs(gather(u) - sum) < 1e-3, `integral at ${u}`);
      assert.ok(Math.abs(ungather(gather(u)) - u) < 2e-3, `inverse at ${u}`);
    }
    sum += rho(u + 0.0005) / 1000;
  }
});

test("the deck is never tested for a hit, so no crest can pop", () => {
  const main = functionBody("main");
  const march = main.slice(main.indexOf(`i < ${DECK_STEPS}`), main.indexOf("float more ="));
  assert.deepEqual(march.match(/[^;{}]*\bbreak;/g)?.map(v => v.trim()), ["if (T < 0.04 || t >= end) break;"]);
});

test("the cones that skip empty rays contain every crag", () => {
  const [lx, ly] = numbers(/vec2 lean\(vec2 l\)\{ return vec2\(l\.x > 0\.0 \? 1\.0 : ([\d.]+), l\.y > 0\.0 \? ([\d.]+) : 1\.0\); \}/);
  const [flat, round] = numbers(/float h = k\.z - k\.w \* \(([\d.]+) \* max\(al\.x, al\.y\) \+ ([\d.]+) \* len\);/);
  const [cone] = numbers(/float s2 = ([\d.]+) \* k\.w \* k\.w/);
  for (let i = 0; i < 360; i++) {
    const x = Math.cos(i * Math.PI / 180), y = Math.sin(i * Math.PI / 180);
    const fall = flat! * Math.max(Math.abs(x) * (x > 0 ? 1 : lx!), Math.abs(y) * (y > 0 ? ly! : 1)) + round!;
    assert.ok(fall >= Math.sqrt(cone!) - 1e-3, `flank at ${i} degrees`);
  }
  const [first, shrink] = [numbers(/float a = ([\d.]+), f = [\d.]+;/)[0]!, numbers(/a \*= ([\d.]+); f \*=/)[0]!];
  const [round2] = numbers(/float e = sqrt\(s \* s \+ ([\d.]+)\);\s*r\.x/), [cragMax] = numbers(/CRAG_MAX = ([\d.]+);/);
  assert.ok(first * (1 + shrink + shrink ** 2) * (0.5 - Math.sqrt(round2!)) <= cragMax!, "marched crags stay under CRAG_MAX");
  const cones = [...functionBody("reach").matchAll(/bracket\(rd, eye, vec4\(([^)]*)\)\);/g)].map(m => m[1]!.split(", ").map(Number));
  assert.deepEqual(cones, PEAKS.map(p => [...p]));
});

test("time only drifts the deck, so a frozen clock draws the same frame", () => {
  assert.doesNotMatch(body, /gl_FragCoord|\buDpr\b/, "no per-pixel dither in the scene");
  // Drift must stay continuous: quantized or wrapped time would step the clouds.
  assert.doesNotMatch(body, /(?:floor|fract|mod|step)\s*\([^;]*\buTime\b/);
  for (const name of ["peakGap", "peakEnv", "crag"]) assert.doesNotMatch(functionBody(name), /\buTime\b/, `${name} stands still`);
  for (const name of ["deck", "deckBulk"]) assert.match(functionBody(name), /vec2 p = q \+ drift\(\);/, `${name} rides the wind`);
});

test("detail finer than a pixel fades out instead of sparkling", () => {
  assert.match(functionBody("crag"), /w = a \* \(1\.0 - ss\([\d.]+, [\d.]+, f \* fp\)\)/);
  // the two finest deck scales ease out with distance, in the march and in its light
  const fades = [...functionBody("main").matchAll(/\b(mid|fine|curl) = clamp\(([\d.]+) - ([\d.]+) \* tc?, ([\d.]+), 1\.0\)/g)];
  assert.deepEqual(fades.map(m => m[1]), ["mid", "fine", "curl"]);
  for (const [, name, from, rate] of fades) assert.ok(Number(from) >= 1 && Number(rate) > 0, name);
});
