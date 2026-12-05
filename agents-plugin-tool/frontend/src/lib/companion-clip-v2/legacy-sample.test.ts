import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { createContext, runInContext } from "node:vm";
import type { LegacyClip } from "./legacy.ts";
import { compileLegacyClip } from "./legacy-sample.ts";
import type { LegacySampleOptions } from "./legacy-sample.ts";

function reference(withIK: boolean) {
  const companion: {
    vrmClip?: { sampleClip(clip: LegacyClip, time: number, opts?: LegacySampleOptions): unknown };
    vrmIk?: { resolveFingerSpec: LegacySampleOptions["resolveFingers"] };
  } = {};
  const context = createContext({ window: { WsCompanion: companion } });
  const assets = new URL("../../../../internal/wsdashboard/assets/", import.meta.url);
  const load = (name: string) => runInContext(readFileSync(new URL(name, assets), "utf8"), context);
  if (withIK) load("dashboard-companion-vrm-ik.js");
  load("dashboard-companion-vrm-variants.js");
  load("dashboard-companion-vrm-clip.js");
  return { sample: companion.vrmClip!.sampleClip, resolveFingers: companion.vrmIk?.resolveFingerSpec };
}

function clip(keyframes: LegacyClip["keyframes"], overrides: Partial<LegacyClip> = {}): LegacyClip {
  return { schema: "ws-companion-clip/v1", key: "legacy_test", duration_s: 2, keyframes, ...overrides };
}

function assertParity(
  source: LegacyClip,
  times: number[],
  { withIK = false, ...opts }: LegacySampleOptions & { withIK?: boolean } = {},
) {
  const expected = reference(withIK);
  const compiled = compileLegacyClip(source);
  for (const time of times) {
    const actual = compiled.sample(time, { ...opts, resolveFingers: expected.resolveFingers });
    // A realm-neutral clone preserves undefined, NaN and signed zero.
    assert.deepStrictEqual(structuredClone(actual), structuredClone(expected.sample(source, time, opts)), `time ${time}`);
    if (actual.expression) assert.equal(Object.getPrototypeOf(actual.expression), null);
  }
}

test("legacy sampling matches the classic source easing and segment selection exactly", () => {
  const source = clip([
    { t: 0.125, easing: " Ease-Out-Back ", ease: "ease_in", head: { yaw_deg: 0 } },
    { t: 0.4, ease: "spring", head: { yaw_deg: 10, roll_deg: 5 } },
    { t: 0.40002, easing: "step", head: { yaw_deg: -3, turn_deg: 8 } },
    { t: 0.8, head: { yaw_deg: 5, pitch_deg: 1 } },
    { t: 1.1, easing: " ", head: { yaw_deg: 7 } },
    { t: 1.4, ease: "ease_out", head: { yaw_deg: 8 } },
    { t: 1.8, ease: "unknown", head: { yaw_deg: 20 } },
  ], { easing: "ease_in", ease: "ease_out" });
  const compiled = compileLegacyClip(source);
  assert.equal(compiled.key, source.key);
  assert.equal(compiled.duration, 2000);
  assert.equal(compiled.loop, false);
  assert.deepStrictEqual(compiled.fade, [220, 220]);
  assert.ok(compiled.sample(0.3).head!.yaw_deg > 10);
  assertParity(source, [
    -0, 0, 0.125, 0.1278, 0.169, 0.3, 0.4, 0.40001, 0.40002, 0.459, 0.732,
    0.8, 0.813, 0.935, 1.1, 1.123, 1.209, 1.4, 1.4403, 1.67, 1.8, 2, 4,
    NaN, Infinity, -Infinity,
  ]);
  assertParity(source, [-3, -0.01, 0, 1.8, 1.81, 1.9, 2, 2.3, 5, Number.MAX_VALUE], { loop: true });
  assertParity(source, [-4, -0.01, 0.2, 1, 1.9, 2, 2.5, 3, 4, 6, Number.MAX_VALUE], { loop: true, duration_s: 1 });
  assertParity(source, [0, 1.1, 3.6, 3.99, 4, 9], { duration_s: 4 });
  assertParity(source, [0, 0.05, 0.1, 1.2], { duration_s: -1 });
  assertParity(source, [0, 15, 29, 30, 31], { duration_s: 40 });
  assertParity(source, [0, 0.3, 1.9, 2], { duration_s: NaN });
});

test("legacy loop wraps interpolate the last segment only when there is a tail", () => {
  for (const end of [1.5, 1.99995, 2]) {
    const source = clip([
      { t: 0.125, head: { yaw_deg: 10 } },
      { t: end, ease: "ease_out_back", head: { yaw_deg: -1 } },
    ], { loop: true });
    assertParity(source, [-2, -0.1, 0, 0.124, end, 1.8, 1.99997, 2, 2.125, 6.1]);
    assertParity(source, [-0.1, end, 2, 2.125], { loop: false });
  }
});

test("legacy hand, finger, expression and attachment samples match the rig's classic script", () => {
  const source = clip([
    {
      t: 0,
      hands: {
        left: { ik: [0.2, 0.7, 0.5], fingers: { curl: Array(15).fill(0.8), thumb_opp: 0.7 } },
        right: { pole: [0.1, 0.2, 0.3] },
      },
      expression: JSON.parse('{"happy":0.6,"tiny":0.001,"__proto__":0.35,"constructor":0.1}'),
      target_attach: {
        gaze: { space: "camera", weight: 0.1 },
        head: { space: "bone:chest", offset: [1, 0, 3] },
        hand_l: { space: "free" },
      },
      prop: "smartphone",
    },
    {
      t: 1,
      ease: "ease_out_back",
      head: { lean_deg: -10, roll_deg: 2 },
      hands: { left: { pole: [-1, 2, 3], fingers: { spread: 0.5 } } },
      expression: JSON.parse('{"sad":0.8,"__proto__":0.5,"toString":0.9}'),
      target_attach: {
        gaze: { space: "camera", offset: [1, 2, 3] },
        head: { space: "prop:smartphone#screen", weight: 0.4 },
        hand_l: { space: "camera", weight: 0.8 },
        hand_r: { space: "bone:hips" },
      },
      socket_handoff: { prop: "smartphone", to_socket: "palm_r" },
    },
    { t: 2, hands: { right: { ik: [1, 2, 3], fingers: { thumb_opp: 1 } } }, expression: { sad: 0, happy: 1 } },
  ], { easing: "linear" });
  const times = [0, 0.002, 0.25, 0.4999999, 0.5, 0.501, 0.99, 1, 1.1, 1.3, 1.8, 1.9999, 2, 2.3];
  assertParity(source, times, { withIK: true });
  assertParity(source, times);
});

test("legacy single-key clips preserve null channels and ignore absent decks", () => {
  const source = clip([{ t: 0.00003 }], { duration_s: 1.00007 });
  assertParity(source, [-1, 0, 0.3, 1.00007, 3]);
  assertParity(source, [-1, 0, 0.3, 1.00007, 3], { loop: true });
  assert.equal(compileLegacyClip(source).duration, 1.00007 * 1000);
});

test("legacy sampling ignores inherited object keys", () => {
  const frame = {
    t: 0,
    head: Object.assign(Object.create({ yaw_deg: 45 }), { pitch_deg: 10 }),
    hands: Object.create({ left: { ik: [1, 2, 3] } }),
    expression: Object.assign(Object.create({ ignored: 1 }), { kept: 0.4 }),
    target_attach: Object.create({ gaze: { space: "camera" } }),
  };
  const sample = compileLegacyClip(clip([frame])).sample(0);
  assert.equal(sample.head?.yaw_deg, 0);
  assert.equal(sample.head?.pitch_deg, 10);
  assert.equal(sample.hands.left, null);
  assert.equal(sample.target_attach, null);
  assert.deepStrictEqual(Object.keys(sample.expression!), ["kept"]);
});
