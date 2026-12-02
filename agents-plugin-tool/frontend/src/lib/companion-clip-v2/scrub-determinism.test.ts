import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import { test } from "node:test";
import { loadClipClosure } from "./closure.ts";
import { compileClosure } from "./compile.ts";
import { createMixer } from "./mixer.ts";
import type { MixerHost } from "./mixer.ts";
import { createPlayback } from "./playback.ts";
import { IDENTITY } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";
import type { AnchorFrame } from "./value.ts";

const library = new URL("../../../../internal/wsdashboard/assets/companion/clip-std/", import.meta.url);
const desk: AnchorFrame = { position: [0.2, 0.7, 0.3], rotation: IDENTITY };

interface Snapshot { hand: number[]; handRot: number[]; phone: number[]; phoneRot: number[]; look: number[] }

// A persistent rig stand-in: the phone object and the palm keep last frame's pose,
// exactly like the Three.js objects the live host reads anchors from.
function createRig() {
  let phone: AnchorFrame = { position: [9, 9, 9], rotation: [0.3, 0.2, 0.1, 0.9] };
  const rest: AnchorFrame = { position: [-4, 5, 6], rotation: [0.5, 0.5, 0.5, 0.5] };
  let palm = rest;
  let hand: { point: Vec3; rotation: Quat } = { point: [0, 0, 0], rotation: IDENTITY };
  let look: Vec3 = [7, 7, 7];
  const host: MixerHost = {
    anchor(name) {
      if (name === "desk#spot") return desk;
      if (name === "palm_l") return palm;
      if (name.startsWith("phone#")) return { position: [phone.position[0], phone.position[1] + 0.01, phone.position[2]], rotation: phone.rotation };
      if (name === "head") return { position: [0, 1.5, 0], rotation: IDENTITY };
      return undefined;
    },
    base: () => ({ bones: new Map() }),
    // The bone pose pass runs before staging, so the palm starts every frame at the rest pose.
    pose() { palm = rest; hand = { point: [0, 0, 0], rotation: IDENTITY }; },
    propAnchor: (_name, _anchor, transform) => ({ position: [transform.position[0], transform.position[1] + 0.01, transform.position[2]], rotation: transform.rotation }),
    arm(target) {
      hand = { point: target.point, rotation: target.rotation ?? IDENTITY };
      palm = { position: [target.point[0] + 0.02, target.point[1], target.point[2]], rotation: hand.rotation };
    },
    prop(target) {
      phone = { position: target.transform.position, rotation: target.transform.rotation };
    },
    eyes(target) { if (target && "point" in target) look = [...target.point]; },
  };
  const mixer = createMixer(host);
  return {
    eval(playback: ReturnType<typeof createPlayback>, total: number): Snapshot {
      mixer.frame(playback.eval(total, host, { scrub: true }).sources, { total, dt: 0, scrub: true });
      return { hand: [...hand.point], handRot: [...hand.rotation], phone: [...phone.position], phoneRot: [...phone.rotation], look: [...look] };
    },
  };
}

function distance(a: Snapshot, b: Snapshot): number {
  let worst = 0;
  for (const key of Object.keys(a) as (keyof Snapshot)[]) a[key].forEach((v, i) => { worst = Math.max(worst, Math.abs(v - b[key][i]!)); });
  return worst;
}

async function phoneCheck() {
  const closure = await loadClipClosure("std:motion/phone_check", (source, ref) => (
    source === "std" ? readFileSync(new URL(ref.slice(4) + ".clip2.json", library), "utf8") : undefined));
  return createPlayback(compileClosure(closure));
}

async function synthetic() {
  const text = JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", dur: 3, steps: [
    ["prop", "phone", ["attach", "desk#spot"], { show: true, rot_of: "desk#spot" }],
    ["at", 0.15], ["ik", "hand_l", ["pos_of", "phone#grip"], { rot_of: "phone#grip", dur: 0.25 }],
    ["at", 0.42], ["prop", "phone", ["attach", "palm_l"], { dur: 0.1 }], ["ik_off", "hand_l", { dur: 0.3 }],
  ] });
  return createPlayback(compileClosure(await loadClipClosure("root", (source, ref) => (
    source === "v2" && ref === "root" ? text : undefined))));
}

for (const [name, make] of [["phone_check", phoneCheck], ["synthetic ik -> attach + ik_off", synthetic]] as const) {
  test(`${name}: scrub result is independent of direction and history`, async () => {
    const playback = await make();
    const worst: Record<string, number> = {};
    for (const T of [0.45, 0.55, 0.65, 1.0, 1.5]) {
      const fresh = createRig().eval(playback, T);
      const forward = createRig();
      for (const t of [0, 0.2, 0.4, T]) forward.eval(playback, t);
      const forwardAt = forward.eval(playback, T);
      const back = createRig();
      back.eval(playback, 1.5);
      const backAt = back.eval(playback, T);
      const back25 = createRig();
      back25.eval(playback, 2.5);
      const back25At = back25.eval(playback, T);
      for (const [label, got] of [["forward", forwardAt], ["back1.5", backAt], ["back2.5", back25At]] as const) {
        const d = distance(fresh, got);
        worst[label] = Math.max(worst[label] ?? 0, d);
        assert.ok(d < 1e-5, `${name} T=${T} ${label} differs by ${d}`);
      }
    }
    console.log(`${name} worst deviation`, JSON.stringify(worst));
  });
}
