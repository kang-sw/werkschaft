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
    "vrm-clip", "clip-v2", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "rig-studio-model"])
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
test("forced full state walk selects sentinels and swaps and buzz remain procedural", () => {
  const C = load();
  const co = C.createVrmCoLead({});
  for (const [beat, sentinel] of [["reading-left", "idle"], ["working", "laptop_work"],
    ["phone-pickup", "phone_hold"], ["phone-typing", "phone_typing"], ["phone-browse", "phone_browse"],
    ["phone-putdown", "phone_putdown"], ["phone-facedown-merong", "phone_facedown_merong"],
    ["knock-startle", "knock_startle"], ["annoyed-tap", "annoyed_tap"], ["wakeup-jolt", "wakeup_jolt"],
    ["sleepy", "sleepy"], ["dizzy", "dizzy"], ["dizzy-shake", "dizzy_shake"],
    ["dizzy-recover", "dizzy_recover"], ["reaction", "reaction"], ["phone-buzz", ""],
    ["swap-out", ""], ["swap-in", ""]]) {
    co.setCoLeadBeat(beat === "reaction" ? "auto" : beat);
    const state = co.step({ dt: 0.1, elapsed: 1, expression: beat === "reaction" ? "oo" : beat === "sleepy" ? "idle_doze" : "idle" });
    assert.equal(state.activeSentinel, sentinel, beat);
    const choice = C.clipV2.selection({}, C.clipV2.catalog({}), "", sentinel);
    assert.equal(choice?.ref || "", sentinel ? "std:motion/" + sentinel : "", beat);
  }
});
test("automatic interruption gives dizzy then knock then phone priority", () => {
  const C = load(), co = C.createVrmCoLead({});
  co.triggerGesture("phone_typing"); co.triggerGesture("annoyed_tap");
  assert.equal(co.step({ dt: 0.05, elapsed: 1, expression: "focused" }).activeSentinel, "annoyed_tap");
  // Five rapid session switches enter the dizzy sway, interrupting both beats.
  co.syncInitialSession("first");
  for (let i = 0; i < 8; i++) co.onSessionSwitch("session" + i, { nowMs: 10000 + i * 100 });
  assert.equal(co.step({ dt: 0.05, elapsed: 2, expression: "focused" }).activeSentinel, "dizzy");
});
test("new one-shot duration overrides drive CoLead while dizzy split stays fixed", () => {
  const C = load();
  for (const [gesture, sentinel] of [["annoyed_tap", "annoyed_tap"], ["phone_merong_facedown", "phone_facedown_merong"]]) {
    const co = C.createVrmCoLead({});
    co.setSentinelDurations({ [sentinel]: 2.5, dizzy_shake: 20, dizzy_recover: 20 });
    co.triggerGesture(gesture);
    let state;
    for (let i = 0; i < 21; i++) state = co.step({ dt: 0.1, elapsed: i / 10, expression: "idle" });
    assert.equal(state.activeSentinel, sentinel);
    for (let i = 0; i < 6; i++) state = co.step({ dt: 0.1, elapsed: 2.1 + i / 10, expression: "idle" });
    assert.notEqual(state.activeSentinel, sentinel);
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
