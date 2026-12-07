const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const read = name => fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-" + name + ".js"), "utf8");
function load() {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController, setTimeout, clearTimeout,
    console, performance: { now: () => 0 } });
  for (const name of ["builtins", "packs", "vrm-fx", "vrm-motion", "vrm-actuators", "vrm-props-paint", "vrm-props-stickers",
    "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-ik",
    "vrm-clip", "clip-v2", "vrm-colead", "rig-studio-model"])
    vm.runInContext(read(name), context);
  return context.window.WsCompanion;
}
const expected = {
  idle: [true, "none", "idle / ambient"], laptop_work: [true, "laptop", "laptop working"],
  phone_hold: [false, "smartphone", "phone held"], phone_typing: [true, "smartphone", "phone typing"],
  phone_putdown: [false, "smartphone", "phone putdown"], knock_startle: [false, "none", "glass knock"],
  wakeup_jolt: [false, "none", "wake from doze"], sleepy: [true, "none", "sleepy"],
  reaction: [true, "none", "reaction"], dizzy: [true, "none", "dizzy"],
  dizzy_shake: [false, "none", "dizzy shake"], dizzy_recover: [false, "none", "dizzy recover"],
  annoyed_tap: [false, "none", "annoyed tap"], phone_browse: [true, "smartphone", "phone browse"],
  phone_facedown_merong: [false, "smartphone", "phone facedown merong"]
};
test("runtime and Studio share all 15 sentinel defaults and std seeds", () => {
  const C = load();
  assert.deepEqual([...C.vrmClip.SENTINEL_KEYS], Object.keys(expected));
  assert.equal(C.rigStudio.SENTINEL_KEYS, C.vrmClip.SENTINEL_KEYS);
  assert.equal(C.rigStudio.SENTINEL_DEFAULTS, C.vrmClip.SENTINEL_DEFAULTS);
  for (const [key, [loop, prop, beat]] of Object.entries(expected)) {
    const def = C.rigStudio.SENTINEL_DEFAULTS[key];
    assert.deepEqual([def.loop, def.prop, def.beat], [loop, prop, beat], key);
    assert.equal(C.vrmClip.SENTINEL_LOOP_DEFAULT[key], loop);
    assert.equal(C.rigStudio.SENTINEL_STD_SEED[key], "std:motion/" + key);
    const clip = C.rigStudio.makeDefaultClip(key);
    assert.equal(clip.loop, loop, key);
  }
});



test("old JS key set ignores new v2 sentinel entries and falls through procedurally", () => {
  const C = load();
  const old = ["idle", "laptop_work", "phone_hold", "phone_typing", "phone_putdown", "knock_startle", "wakeup_jolt"];
  C.vrmClip.SENTINEL_KEYS = old;
  for (const key of Object.keys(expected).slice(7)) {
    const manifest = { clips_v2: { sentinels: { [key]: {} } } };
    const entries = C.clipV2.catalog(manifest);
    assert.equal(entries.has(key), false);
    assert.equal(C.clipV2.selection({}, entries, "", key), null);
  }
});
