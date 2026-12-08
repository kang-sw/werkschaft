import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { loadClipClosure } from "./closure.ts";
import { compileClosure } from "./compile.ts";
import { createPlayback } from "./playback.ts";
import type { IKTarget } from "./track.ts";
import { createMixer } from "./mixer.ts";
import { IDENTITY } from "./math.ts";
import type { Vec3 } from "./math.ts";
import type { AnchorFrame } from "./value.ts";

const assets = new URL("../../../../internal/wsdashboard/assets/companion/", import.meta.url);

for (const scrub of [false, true]) test(`coffee interrupted grip follows staged prop (scrub=${scrub})`, async () => {
  const playback = createPlayback(compileClosure(await loadClipClosure("coffee_sip", (source, ref) =>
    readFileSync(new URL(source === "std" ? "clip-std/" + ref.slice(4) + ".clip2.json"
      : "default-pack/clips-v2/coffee_sip.clip2.json", assets), "utf8"))));
  let coffee: AnchorFrame = { position: [0, 0, 0], rotation: IDENTITY };
  let point: Vec3 = [0, 0, 0];
  let captured: (IKTarget & { weight: number }) | undefined;
  const anchor = (name: string): AnchorFrame => name.startsWith("coffee") ? coffee
    : { position: name === "chest" ? [0, 1, 0] : [0, 0, 0], rotation: IDENTITY };
  const mixer = createMixer({ anchor, captureIK: scrub ? undefined : () => captured, base: () => ({ bones: new Map() }), pose() {},
    prop(target) { if (target.name === "coffee") coffee = target.transform; },
    arm(target) { if (target.effector === "hand_r") {
      point = target.point;
      captured = { ...target, blendFrom: undefined, blendAlpha: undefined, weight: 1 };
    } },
  });
  const times = [...new Set([0, .14, .61, .62, 1.20, 1.55, 2.09, 2.85, 3.02,
    ...Array.from({ length: 241 }, (_, i) => (62 + i) / 100),
    ...Array.from({ length: 176 }, (_, i) => (415 + i) / 100)])].sort((a, b) => a - b);
  const distances: [number, number][] = [];
  for (const time of times) {
    mixer.frame(playback.eval(time, { anchor }, { scrub }).sources, { total: time, dt: .01 });
    if (time >= .62) distances.push([time, Math.hypot(...point.map((v, i) => v - coffee.position[i]!))]);
  }
  console.log("grip distances", scrub, distances.filter(([t]) => [.62, 1.20, 1.55, 2.09, 2.85, 3.02].includes(t)),
    "max", distances.reduce((a, b) => a[1] > b[1] ? a : b));
  assert.ok(distances.every(([, d]) => d < .065), "grip stays within authored offset and interrupted reach residual");
});

test("interrupted constant IK interpolates without snapping", async () => {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "constant", dur: 4,
    fade: [0, "hold"], steps: [
      ["ik", "hand_r", ["pos_of", "a"]],
      ["at", .1], ["ik", "hand_r", ["pos_of", "b"], { dur: 1, ease: "linear" }],
      ["at", .6], ["ik", "hand_r", ["pos_of", "c"], { dur: 2, ease: "linear" }],
    ] });
  const playback = createPlayback(compileClosure(await loadClipClosure("constant", () => raw)));
  let x = 0;
  const anchor = (name: string): AnchorFrame => ({
    position: [name === "b" ? 1 : name === "c" ? 2 : 0, 0, 0], rotation: IDENTITY,
  });
  const mixer = createMixer({ anchor, base: () => ({ bones: new Map() }), pose() {},
    arm(target) { x = target.point[0]; } });
  for (const [time, expected] of [[0, 0], [.1, 0], [.599, .499], [.6, .499], [1.6, 1.2495], [2.6, 2]]) {
    mixer.frame(playback.eval(time!, { anchor }).sources, { total: time!, dt: .01 });
    assert.ok(Math.abs(x - expected!) < 1e-9, `${time}: ${x} vs ${expected}`);
  }
});
