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
const laptopKeyboard: AnchorFrame = { position: [0.6, 0.4, 0.3], rotation: IDENTITY };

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
      if (name === "desk#surface") return { position: desk.position, rotation: IDENTITY };
      if (name === "laptop#keyboard") return laptopKeyboard;
      if (name === "palm_l") return palm;
      if (name.startsWith("phone#")) return { position: [phone.position[0], phone.position[1] + 0.01, phone.position[2]], rotation: phone.rotation };
      if (name === "chest") return { position: [0, 0, 0], rotation: IDENTITY };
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
    eval(playback: ReturnType<typeof createPlayback>, total: number, dt?: number, release?: number): Snapshot {
      if (dt === undefined) mixer.frame(playback.eval(total, host, { scrub: true, release }).sources, { total, dt: 0, scrub: true });
      else mixer.frame(playback.eval(total, host, { release }).sources, { total, dt });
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

async function synthetic(attach: Record<string, unknown> = { dur: 0.1 }) {
  const text = JSON.stringify({ schema: "ws-companion-clip/v2", key: "root", dur: 3, steps: [
    ["prop", "phone", ["attach", "desk#spot"], { show: true, rot_of: "desk#spot" }],
    ["at", 0.15], ["ik", "hand_l", ["pos_of", "phone#grip"], { rot_of: "phone#grip", dur: 0.25 }],
    ["at", 0.42], ["prop", "phone", ["attach", "palm_l"], attach], ["ik_off", "hand_l", { dur: 0.3 }],
  ] });
  return createPlayback(compileClosure(await loadClipClosure("root", (source, ref) => (
    source === "v2" && ref === "root" ? text : undefined))));
}

const zeroDuration = () => synthetic({});
const deskGrip = [desk.position[0], desk.position[1] + 0.01, desk.position[2]];
const clips = [["phone_check", phoneCheck], ["synthetic ik -> attach + ik_off", synthetic], ["dur 0 attach + ik_off", zeroDuration]] as const;

// While ik_off fades, the hand target must come from the pinned desk grip, never the palm-attached phone.
function assertDesk(name: string, T: number, got: Snapshot): void {
  const d = Math.hypot(...got.hand.map((v, i) => v - deskGrip[i]!));
  assert.ok(d < 1e-4, `${name} T=${T} hand target is ${d} from the desk grip`);
}

const deskPinned = new Set(["synthetic ik -> attach + ik_off", "dur 0 attach + ik_off"]);

for (const [name, make] of clips) {
  test(`${name}: scrub result is independent of direction and history`, async () => {
    const playback = await make();
    const worst: Record<string, number> = {};
    const times = name === "phone_check" ? [0.2, 0.3] : [0.45, 0.55, 0.6, 0.65, 1.0, 1.5];
    for (const T of times) {
      const fresh = createRig().eval(playback, T);
      if (deskPinned.has(name) && T < 0.72) assertDesk(name, T, fresh);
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
        if (deskPinned.has(name) && T < 0.72) assertDesk(`${name} ${label}`, T, got);
        const d = distance(fresh, got);
        worst[label] = Math.max(worst[label] ?? 0, d);
        assert.ok(d < 1e-5, `${name} T=${T} ${label} differs by ${d}`);
      }
    }
    console.log(`${name} worst deviation`, JSON.stringify(worst));
  });
}

for (const [name, make] of clips.filter(([name]) => deskPinned.has(name))) {
  test(`${name}: live playback keeps phone#grip pinned to the desk through ik_off`, async () => {
    const playback = await make();
    const rig = createRig();
    let last = 0;
    for (const t of [0, 0.15, 0.42, 0.45, 0.55, 0.6, 0.65, 0.72]) {
      const got = rig.eval(playback, t, Math.max(t - last, 1e-3));
      last = t;
      if (t >= 0.42 && t < 0.72) assertDesk(name, t, got);
    }
    const seek = createRig().eval(playback, 0.55, 0.016);
    assertDesk(name, 0.55, seek);
  });

  test(`${name}: cold live seek on a brand-new playback reads the pinned desk grip`, async () => {
    const cold = await make(); // fresh playback: no memory.last, so the pin is the only source
    assertDesk(name, 0.55, createRig().eval(cold, 0.55, 1 / 60));
  });
}

test("phone_check: live playback keeps the carried phone stable through its tap loop and ik_off", async () => {
  const playback = await phoneCheck();
  const rig = createRig();
  rig.eval(playback, 0, 1e-3);
  const keyboard = rig.eval(playback, 0.15, 0.15);
  const carried = rig.eval(playback, 1.15, 1);
  // Release the loop at 1.15 so the final sample traverses putdown and ik_off;
  // without this option, 2.9 wraps back into the [1.15, 2.5] loop.
  const throughPutdown = rig.eval(playback, 2.9, 1.75, 1.15);
  assert.notDeepEqual(keyboard.phone, [9, 9, 9]);
  assert.notDeepEqual(carried.phone, keyboard.phone);
  assert.deepEqual(throughPutdown.hand, [0, 0, 0]);
  assert.deepEqual(throughPutdown.phone, keyboard.phone);
});
