import assert from "node:assert/strict";
import { test } from "node:test";
import { loadClipClosure } from "./closure.ts";
import { compileClosure } from "./compile.ts";
import { createPlayback } from "./playback.ts";
import { createMixer } from "./mixer.ts";
import type { MixerHost } from "./mixer.ts";
import type { Transform } from "./track.ts";

const rest: Transform = { position: [1, 2, 3], rotation: [0, 0, 0, 1] };
async function playback(steps: unknown[]) {
  const text = JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", dur: 2, steps });
  return createPlayback(compileClosure(await loadClipClosure("root", () => text)));
}
for (const name of ["laptop", "phone", "smartphone", "coffee"]) {
  for (const scrub of [false, true]) test(`${name} detach rest is deterministic (scrub=${scrub})`, async () => {
    const p = await playback([["prop", name, ["detach"], { offset: [0, ["sig", "rail.vel"], 0], show: true }]]);
    let current = rest;
    let dip = 0;
    const host: MixerHost = {
      signal: () => dip,
      anchor: () => undefined, base: () => ({ bones: new Map() }), pose() {},
      captureProp: () => current, capturePropRest: () => rest,
      prop: target => { current = target.transform; },
    };
    const mixer = createMixer(host);
    const sample = (t: number) => {
      dip = t === 0 || t === .62 ? 0 : -.34;
      mixer.frame(p.eval(t, host, { scrub }).sources, { total: t, dt: .016, scrub });
      return current;
    };
    const expected = new Map<number, Transform>();
    for (const t of [0, .06, .62, 1.10, 0, .06, .62, 1.10, 0]) {
      const got = sample(t);
      if (expected.has(t)) assert.deepEqual(got, expected.get(t));
      else expected.set(t, got);
    }
    assert.deepEqual(current, rest);
  });
}
test("attach to desk#laptop compiles and detach preserves the preceding placement", async () => {
  const p = await playback([["prop", "laptop", ["attach", "desk#laptop"], { offset: [0, 1, 0], show: true }],
    ["at", .5], ["prop", "laptop", ["detach"], { show: true }]]);
  let current = rest;
  const host: MixerHost = { anchor: () => rest, base: () => ({ bones: new Map() }), pose() {},
    capturePropRest: () => rest, prop: target => { current = target.transform; } };
  const mixer = createMixer(host);
  for (const t of [0, .5, .7]) mixer.frame(p.eval(t, host).sources, { total: t, dt: .016 });
  assert.deepEqual(current.position, [1, 3, 3]);
  await playback([["prop", "laptop", ["world", ["pos_of", "desk#laptop"]], { show: true }]]);
});

test("legacy hosts capture an initial detach only once per cue", async () => {
  const p = await playback([["prop", "laptop", ["detach"], { offset: [0, -.34, 0], show: true }]]);
  let current = rest, captures = 0;
  const host: MixerHost = { anchor: () => undefined, base: () => ({ bones: new Map() }), pose() {},
    captureProp: () => { captures++; return current; }, prop: target => { current = target.transform; } };
  const mixer = createMixer(host);
  for (const t of [0, .06, .62, 1.10]) mixer.frame(p.eval(t, host).sources, { total: t, dt: .016 });
  assert.equal(captures, 1);
  assert.deepEqual(current.position, [1, 1.66, 3]);
});
