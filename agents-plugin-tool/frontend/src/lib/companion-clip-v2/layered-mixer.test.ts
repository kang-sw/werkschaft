import assert from "node:assert/strict";
import { test } from "node:test";
import { compileClosure } from "./compile.ts";
import type { Program } from "./compile.ts";
import { loadClipClosure } from "./closure.ts";
import { createLayeredClipMixer } from "./layered-mixer.ts";
import { createPlayer } from "./player.ts";
import { sampleTrack } from "./track.ts";

const inputs = { anchor: () => undefined };
async function fixture(key = "a", header = {}, steps: unknown[][] = [["bone", "head", 20, 0, 0]]) {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 2, fade: [0.2, 0.2], ...header, steps });
  return compileClosure(await loadClipClosure(key, (source, ref) => source === "v2" && ref === key ? raw : undefined));
}
function close(actual: number, expected: number) {
  assert.ok(Math.abs(actual - expected) < 1e-8, `${actual} != ${expected}`);
}

test("unchanged layer identity keeps the clock and eases weight and speed including speed zero", async () => {
  const p = await fixture("a", { loop: true });
  const m = createLayeredClipMixer(() => p);
  m.setState({ base: { clip: "a" } });
  m.frame(0.2, inputs);
  close(m.state()!.time, 0.2);
  m.setState({ base: { clip: "a", weight: 0.2, speed: 0, crossfadeMs: 200 } });
  m.frame(0.1, inputs);
  close(m.state()!.layers[0]!.speed, 0.5);
  close(m.state()!.layers[0]!.weight, 0.6);
  const halfway = m.state()!.time;
  m.frame(0.1, inputs);
  const stopped = m.state()!.time;
  assert.ok(stopped >= halfway);
  m.frame(0.1, inputs);
  close(m.state()!.time, stopped);
});

for (const [ease, atQuarter] of [["linear", 0.25], ["in", 0.0625], ["out", 0.4375], ["inOut", 0.125]] as const) {
  test(`transition envelope uses ${ease} easing`, async () => {
    const p = await fixture("a", { loop: true });
    const m = createLayeredClipMixer(() => p);
    m.setState({ base: { clip: "a", fadeInMs: 400, ease } });
    close(m.frame(0.1, inputs)[0]!.weight, atQuarter);
  });
}

test("clip, section, range and seq changes crossfade; repeated one-shots stay finished", async () => {
  const a = await fixture("a", { dur: 0.3, fade: [0, 0.1] }, [
    ["mark", "first"], ["bone", "head", 20, 0, 0], ["at", 0.15], ["mark", "second"],
  ]);
  const b = await fixture("b", { loop: true });
  const m = createLayeredClipMixer(key => key === "a" ? a : b);
  m.setState({ overlays: [{ id: "hand", clip: "a", seq: 1 }] });
  for (let n = 0; n < 5; ++n) m.frame(0.1, inputs);
  assert.equal(m.state()!.layers[0]!.finished, true);
  m.setState({ overlays: [{ id: "hand", clip: "a", seq: 1 }] });
  assert.equal(m.frame(0.1, inputs).length, 0);
  m.setState({ overlays: [{ id: "hand", clip: "a", seq: 2 }] });
  assert.ok(m.frame(0.05, inputs).length);
  m.setState({ overlays: [{ id: "hand", clip: "b", crossfadeMs: 200 }] });
  assert.equal(m.frame(0.05, inputs).length, 2);
  m.setState({ overlays: [{ id: "hand", clip: "a", section: "second", crossfadeMs: 200 }] });
  assert.equal(m.frame(0.05, inputs).length, 2);
  m.setState({ overlays: [{ id: "hand", clip: "a", startSec: 0, endSec: 0.1, crossfadeMs: 200 }] });
  assert.equal(m.frame(0.05, inputs).length, 2);
});

test("omitted overlays fade using their last fadeOut and release the slot", async () => {
  const p = await fixture("a", { loop: true, fade: [0, 0.5] });
  const m = createLayeredClipMixer(() => p);
  m.setState({ overlays: [{ id: "x", clip: "a", fadeOutMs: 200 }] });
  m.frame(0.1, inputs);
  m.setState({ base: null });
  close(m.frame(0.1, inputs)[0]!.weight, 0.5);
  assert.equal(m.frame(0.1, inputs).length, 0);
  assert.equal(m.state(), null);
});

test("section uses first matching mark and next tick; range wraps emit only its two half-open segments", async () => {
  const p = await fixture("a", { loop: [0, 2], fade: [0, 0] }, [
    ["mark", "outside"], ["bone", "head", 10, 0, 0],
    ["at", 0.5], ["mark", "start"], ["bone", "head", 20, 0, 0],
    ["at", 0.6], ["mark", "inside"],
    ["at", 0.7], ["mark", "end"], ["bone", "head", 30, 0, 0],
    ["at", 1], ["mark", "start"],
  ]);
  const marks: [string, string, number][] = [];
  const m = createLayeredClipMixer(() => p, { onMark: (name, key, time) => marks.push([name, key, time]) });
  m.setState({ base: { clip: "a", startSec: 0.5, endSec: 0.7, loop: true } });
  m.frame(0.15, inputs);
  m.frame(0.1, inputs);
  assert.deepEqual(marks.map(mark => mark[0]), ["start", "inside", "start"]);
  assert.ok(marks.every(mark => mark[1] === "a" && mark[2] >= 0.5 && mark[2] < 0.7));
  close(m.state()!.time, 0.55);
  m.setState({ base: { clip: "a", section: "start", fadeInMs: 0 } });
  m.frame(0.15, inputs);
  assert.equal(m.state()!.layers[0]!.finished, false, "fade completion follows range end");
  close(m.state()!.time, 0.6);
});

test("unresolved or empty ranges diagnose and fall back to whole clip", async () => {
  const p = await fixture();
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(() => p, { onDiagnostic: text => diagnostics.push(text) });
  m.setState({ base: { clip: "a", section: "missing" } });
  m.frame(0.1, inputs);
  close(m.state()!.time, 0.1);
  m.setState({ base: { clip: "a", startSec: 4, endSec: -1 } });
  m.frame(0.1, inputs);
  close(m.state()!.time, 0.1);
  assert.equal(diagnostics.length, 2);
});

test("budget counts all active and outgoing expansions, refusing last overlays first", async () => {
  const p = await fixture("a", { loop: true });
  const large: Program = { ...p, expandedInstances: 10 };
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(() => large, { onDiagnostic: text => diagnostics.push(text) });
  m.setState({ base: { clip: "a" }, overlays: [
    { id: "one", clip: "a" }, { id: "two", clip: "a" }, { id: "three", clip: "a" }, { id: "four", clip: "a" },
  ] });
  assert.equal(m.frame(0.1, inputs).length, 3);
  assert.deepEqual(m.state()!.layers.map(layer => layer.id), ["base", "one", "two"]);
  assert.ok(diagnostics.some(text => text.includes("32")));
});

test("cold programs retry until warm; suspension freezes clocks and diagnoses once per VRMA entry", async () => {
  const p = await fixture("a", { loop: true });
  let warm = false;
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(() => warm ? p : undefined, { onDiagnostic: text => diagnostics.push(text) });
  m.setState({ base: { clip: "a" } });
  assert.equal(m.frame(0.1, inputs).length, 0);
  warm = true;
  assert.ok(m.frame(0.1, inputs).length);
  const time = m.state()!.time;
  m.suspend(true, "wave.vrma");
  assert.equal(m.frame(0.1, inputs).length, 0);
  m.suspend(true, "wave.vrma");
  m.frame(0.1, inputs);
  close(m.state()!.time, time);
  assert.equal(diagnostics.length, 1);
  m.suspend(false);
  m.frame(0.1, inputs);
  close(m.state()!.time, time + 0.1);
});

test("spawn impulses dedupe by id and seq and pass through their payload", () => {
  const fired: unknown[] = [];
  const m = createLayeredClipMixer(() => undefined, { onSpawn: spawn => fired.push(spawn) });
  const spawn = { id: "spark", seq: 2 };
  m.setState({ spawns: [spawn] });
  m.setState({ spawns: [spawn] });
  m.setState({});
  m.setState({ spawns: [spawn] });
  m.setState({ spawns: [{ ...spawn, seq: 1 }] });
  m.setState({ spawns: [{ ...spawn, seq: 3 }] });
  assert.equal(fired.length, 2);
  assert.equal(fired[0], spawn);
});

test("spawn impulses without onSpawn diagnose once per monotonic (id, seq)", () => {
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(() => undefined, { onDiagnostic: msg => diagnostics.push(msg) });
  m.setState({ spawns: [{ id: "spark", seq: 1 }] });
  m.setState({ spawns: [{ id: "spark", seq: 1 }] });
  m.setState({ spawns: [{ id: "spark", seq: 0 }] });
  m.setState({ spawns: [{ id: "spark", seq: 2 }] });
  assert.equal(diagnostics.length, 2);
  assert.ok(diagnostics[0]!.includes("spark") && diagnostics[0]!.includes("1"));
  assert.ok(diagnostics[1]!.includes("spark") && diagnostics[1]!.includes("2"));
});

test("base and overlays report distinct mark origins; frame reuses output, sources, tracks and value frames", async () => {
  const a = await fixture("a", { loop: true }, [["mark", "a_mark"], ["bone", "head", 20, 0, 0]]);
  const b = await fixture("b", { loop: true }, [["mark", "b_mark"], ["expr", "happy", 0.5]]);
  const marks: string[] = [];
  const m = createLayeredClipMixer(key => key === "a" ? a : b, { onMark: (name, clip) => marks.push(clip + ":" + name) });
  m.setState({ base: { clip: "a" }, overlays: [{ id: "face", clip: "b" }] });
  const first = m.frame(0.1, inputs);
  const source = first[0]!, tracks = source.tracks, track = tracks[0]!, valueFrame = track.frame;
  assert.deepEqual(marks, ["a:a_mark", "b:b_mark"]);
  const next = m.frame(0.1, inputs);
  assert.equal(next, first);
  assert.equal(next[0], source);
  assert.equal(next[0]!.tracks, tracks);
  assert.equal(next[0]!.tracks[0], track);
  assert.equal(next[0]!.tracks[0]!.frame, valueFrame);
  assert.ok(sampleTrack(track, {}));
});

test("legacy default fades and holdLast remain equivalent to createPlayer", async () => {
  const p = await fixture("a", { fade: [0.22, 0.22] });
  const old = createPlayer(), m = createLayeredClipMixer(() => p);
  old.play(p, { token: 1, holdLast: true });
  m.setState({ base: { clip: "a", seq: 1 } }, { token: 1, holdLast: true });
  for (let i = 0; i < 15; ++i) {
    const before = old.frame(0.2, inputs), after = m.frame(0.2, inputs);
    assert.equal(after.length, before.length);
    close(after[0]!.weight, before[0]!.weight);
  }
  assert.equal(m.state()!.holding, old.state()!.holding);
});

test("setState populates state synchronously; stop(true) and immediate base clear drop tails", async () => {
  const a = await fixture("a", { loop: true, fade: [0.2, 0.4] });
  const b = await fixture("b", { loop: true, fade: [0, 0.4] });
  const m = createLayeredClipMixer(key => key === "a" ? a : b);
  m.setState({ base: { clip: "a" } });
  const initial = m.state();
  assert.ok(initial);
  assert.equal(initial.key, "a");
  assert.equal(initial.time, 0);
  assert.ok(m.continuity());

  m.setState({ base: { clip: "a" }, overlays: [{ id: "ov", clip: "b" }] });
  m.frame(0.1, inputs);
  assert.equal(m.continuity(), null, "active overlay disables single-clip continuity");
  m.setState({ base: null, overlays: [{ id: "ov", clip: "b" }] }, { immediate: true });
  const onlyOverlay = m.frame(0.1, inputs);
  assert.equal(onlyOverlay.length, 1);
  assert.equal(m.state()!.layers.length, 1);
  assert.equal(m.state()!.layers[0]!.id, "ov");

  m.stop(true);
  assert.equal(m.frame(0.1, inputs).length, 0);
  assert.equal(m.state(), null);
});

test("section and startSec/endSec together diagnoses and ignores section; oneShot tracks live one-shots", async () => {
  const p = await fixture("a", { dur: 1, fade: [0, 0.1] }, [
    ["mark", "first"], ["bone", "head", 20, 0, 0], ["at", 0.5], ["mark", "second"],
  ]);
  const diagnostics: string[] = [];
  const hookMarks: [string, string, number][] = [];
  const m = createLayeredClipMixer(() => p, { onDiagnostic: msg => diagnostics.push(msg) });
  m.setState({ base: { clip: "a", section: "second", startSec: 0, endSec: 0.4 } });
  assert.equal(diagnostics.length, 1);
  assert.equal(m.oneShot(), true);
  m.frame(0.1, inputs, { onMark: (name, clip, t) => hookMarks.push([name, clip, t]) });
  assert.deepEqual(hookMarks, [["first", "a", 0]]);
  m.suspend(true, "x.vrma");
  assert.equal(m.oneShot(), false);
  assert.equal(m.continuity(), null);
});

test("legacy base release preserves authored loop outro and fires outro marks", async () => {
  const p = await fixture("phone_check", { dur: 2.2, loop: [0.5, 1.5], fade: [0, 0.2] }, [
    ["bone", "head", 10, 0, 0],
    ["at", 0.5], ["mark", "loop_in"], ["bone", "head", 20, 0, 0],
    ["at", 1.5], ["mark", "putdown"], ["bone", "head", 0, 0, 0, { dur: 0.5 }],
  ]);
  const marks: [string, string, number][] = [];
  const m = createLayeredClipMixer(() => p, { onMark: (name, clip, t) => marks.push([name, clip, t]) });
  m.setState({ base: { clip: "phone_check" } }, { token: 1 });
  for (let i = 0; i < 6; ++i) m.frame(0.15, inputs);
  assert.ok(!marks.some(([name]) => name === "putdown"));
  m.setState({ base: null });
  // After 0.3s (> 0.2s fadeOut), the 0.7s authored outro is still at full weight and has fired putdown.
  for (let i = 0; i < 2; ++i) m.frame(0.15, inputs);
  close(m.state()!.weight, 1);
  assert.ok(marks.some(([name, clip, t]) => name === "putdown" && clip === "phone_check" && Math.abs(t - 1.5) < 1e-8));
  for (let i = 0; i < 6; ++i) m.frame(0.15, inputs);
  assert.equal(m.state(), null);
});

test("std layer marks emit canonical timing-ID key while pack clips keep their own key", async () => {
  const stdWave = await fixture("wave", { loop: true }, [["mark", "apex"], ["bone", "head", 15, 0, 0]]);
  const packSwap = await fixture("laptop_swap", { dur: 1 }, [["mark", "trough"], ["bone", "head", -15, 0, 0]]);
  const marks: [string, string, number][] = [];
  const m = createLayeredClipMixer(
    key => key === "std:motion/wave" ? stdWave : packSwap,
    { onMark: (name, clip, t) => marks.push([name, clip, t]) },
  );
  m.setState({ base: { clip: "std:motion/wave" }, overlays: [{ id: "swap", clip: "laptop_swap" }] });
  m.frame(0.1, inputs);
  assert.deepEqual(marks, [["apex", "wave", 0], ["trough", "laptop_swap", 0]]);
  for (const [, clip] of marks) assert.match(clip, /^[a-z\d_-]{1,64}$/i);
});

test("higher-cost base, async-warmed base, and reordered overlays evict last overlays instead of starving base", async () => {
  const baseLight: Program = { ...(await fixture("light", { loop: true })), expandedInstances: 5 };
  const baseHeavy: Program = { ...(await fixture("heavy", { loop: true })), expandedInstances: 16 };
  const ov10: Program = { ...(await fixture("ov", { loop: true })), expandedInstances: 10 };
  let heavyWarm = true;
  const diagnostics: string[] = [];
  const resolve = (key: string) => key === "light" ? baseLight : key === "heavy" ? (heavyWarm ? baseHeavy : undefined) : ov10;
  const m = createLayeredClipMixer(resolve, { onDiagnostic: msg => diagnostics.push(msg) });

  // 1. Existing overlays (10+10) + light base (5) -> heavy base (16) evicts last overlay ("two"), not base.
  m.setState({ base: { clip: "light" }, overlays: [{ id: "one", clip: "ov" }, { id: "two", clip: "ov" }] });
  m.frame(0.1, inputs);
  m.setState({ base: { clip: "heavy" }, overlays: [{ id: "one", clip: "ov" }, { id: "two", clip: "ov" }] });
  m.frame(0.1, inputs);
  assert.deepEqual(m.state()!.layers.map(l => l.id), ["base", "one"]);
  assert.equal(m.state()!.key, "heavy");

  // 2. Reordering overlays under tight budget (base 10 + 3 overlays of 10) keeps new earlier overlays and refuses last.
  const m2 = createLayeredClipMixer(() => ov10, { onDiagnostic: msg => diagnostics.push(msg) });
  m2.setState({ base: { clip: "ov" }, overlays: [{ id: "one", clip: "ov" }, { id: "two", clip: "ov" }, { id: "three", clip: "ov" }] });
  m2.frame(0.1, inputs);
  assert.deepEqual(m2.state()!.layers.map(l => l.id), ["base", "one", "two"]);
  m2.setState({ base: { clip: "ov" }, overlays: [{ id: "three", clip: "ov" }, { id: "one", clip: "ov" }, { id: "two", clip: "ov" }] });
  m2.frame(0.1, inputs);
  assert.deepEqual(m2.state()!.layers.map(l => l.id), ["base", "three", "one"]);

  // 3. Cold heavy base warming asynchronously after overlays are active evicts last overlay instead of starving base.
  heavyWarm = false;
  const m3 = createLayeredClipMixer(resolve, { onDiagnostic: msg => diagnostics.push(msg) });
  m3.setState({ base: { clip: "heavy" }, overlays: [{ id: "one", clip: "ov" }, { id: "two", clip: "ov" }] });
  m3.frame(0.1, inputs);
  assert.deepEqual(m3.state()!.layers.map(l => l.id), ["one", "two"]);
  heavyWarm = true;
  m3.frame(0.1, inputs);
  assert.deepEqual(m3.state()!.layers.map(l => l.id), ["base", "one"]);
  assert.equal(m3.state()!.key, "heavy");
  assert.ok(diagnostics.some(text => text.includes("32")));
});

test("chained >8 overlay ID transitions recycle oldest retiring lanes without double-stepping", async () => {
  const p = await fixture("a", { loop: true, fade: [0, 0.4] });
  const m = createLayeredClipMixer(() => p);
  const batch = (prefix: number) =>
    [0, 1, 2, 3].map(i => ({ id: `ov_${prefix + i}`, clip: "a", fadeOutMs: 400 }));
  const assertUniqueLayers = () => {
    const layers = m.state()!.layers;
    const ids = layers.map(l => l.id);
    assert.equal(new Set(ids).size, ids.length, `duplicate layer ids in state(): ${ids.join(",")}`);
    return layers;
  };

  // Wave 1 (IDs 0..3): 4 active lanes.
  m.setState({ overlays: batch(0) });
  assert.equal(m.frame(0.05, inputs).length, 4);
  assert.deepEqual(assertUniqueLayers().map(l => l.id), ["ov_0", "ov_1", "ov_2", "ov_3"]);

  // Wave 2 (IDs 4..7): all 8 pool lanes occupied (4 active + 4 retiring).
  m.setState({ overlays: batch(4) });
  assert.equal(m.frame(0.05, inputs).length, 8);
  assert.deepEqual(
    assertUniqueLayers().map(l => l.id),
    ["ov_4", "ov_5", "ov_6", "ov_7", "ov_0", "ov_1", "ov_2", "ov_3"],
  );

  // Wave 3 (IDs 8..11): recycles oldest retiring (0..3), keeps newest retiring (4..7) fading out.
  m.setState({ overlays: batch(8) });
  const wave3Sources = m.frame(0.05, inputs);
  assert.equal(wave3Sources.length, 8, "recycled lanes must not remain in retiringOverlays");
  const wave3Layers = assertUniqueLayers();
  assert.deepEqual(
    wave3Layers.map(l => l.id),
    ["ov_8", "ov_9", "ov_10", "ov_11", "ov_4", "ov_5", "ov_6", "ov_7"],
  );
  for (let i = 0; i < 4; ++i) {
    close(wave3Layers[i]!.time, 0.05);
    assert.equal(wave3Layers[i]!.fadingOut, false);
  }
  for (let i = 4; i < 8; ++i) {
    close(wave3Layers[i]!.time, 0.1);
    assert.equal(wave3Layers[i]!.fadingOut, true);
  }

  // Wave 4 (IDs 12, 5, 13, 14): re-introducing retiring ov_5 while pool is full keeps its crossfade
  // and recycles oldest retiring lanes (ov_4, ov_6, ov_7) instead of stealing ov_5.
  m.setState({
    overlays: [
      { id: "ov_12", clip: "a", fadeOutMs: 400 },
      { id: "ov_5", clip: "a", fadeOutMs: 400 },
      { id: "ov_13", clip: "a", fadeOutMs: 400 },
      { id: "ov_14", clip: "a", fadeOutMs: 400 },
    ],
  });
  const wave4Sources = m.frame(0.05, inputs);
  // 4 active + 1 outgoing on re-claimed ov_5 + 4 retiring (ov_8..ov_11) = 9 sources.
  assert.equal(wave4Sources.length, 9);
  const wave4Layers = assertUniqueLayers();
  assert.deepEqual(
    wave4Layers.map(l => l.id),
    ["ov_12", "ov_5", "ov_13", "ov_14", "ov_8", "ov_9", "ov_10", "ov_11"],
  );
  for (let i = 0; i < 4; ++i) close(wave4Layers[i]!.time, 0.05);
  for (let i = 4; i < 8; ++i) close(wave4Layers[i]!.time, 0.1);

  // After fade-out completes, only the 4 active overlays remain.
  for (let n = 0; n < 8; ++n) m.frame(0.05, inputs);
  assert.equal(m.frame(0.05, inputs).length, 4);
  assert.deepEqual(assertUniqueLayers().map(l => l.id), ["ov_12", "ov_5", "ov_13", "ov_14"]);
});

test("duplicate or empty overlay IDs are dropped with diagnostic while keeping strict max-4 cap", async () => {
  const a = await fixture("a", { loop: true });
  const b = await fixture("b", { loop: true });
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(key => key === "a" ? a : b, { onDiagnostic: msg => diagnostics.push(msg) });

  // Fresh state with duplicate IDs keeps first entry and steps it once.
  m.setState({ overlays: [{ id: "hand", clip: "a" }, { id: "hand", clip: "b" }] });
  assert.equal(m.frame(0.1, inputs).length, 1);
  assert.equal(m.state()!.layers.length, 1);
  assert.equal(m.state()!.layers[0]!.id, "hand");
  assert.equal(m.state()!.layers[0]!.clip, "a");
  close(m.state()!.layers[0]!.time, 0.1);
  assert.ok(diagnostics.some(msg => msg.includes("duplicate") && msg.includes("hand")));

  // Re-submitting duplicate ID while already active neither crossfades nor double-steps.
  m.setState({ overlays: [{ id: "hand", clip: "a" }, { id: "hand", clip: "b" }] });
  assert.equal(m.frame(0.1, inputs).length, 1);
  assert.equal(m.state()!.layers[0]!.clip, "a");
  close(m.state()!.layers[0]!.time, 0.2);

  // Strict max-4 cap still applies before dedupe (5th overlay is not promoted), and empty id is dropped.
  diagnostics.length = 0;
  m.setState({
    overlays: [
      { id: "hand", clip: "a" },
      { id: "hand", clip: "b" },
      { id: "", clip: "b" },
      { id: "face", clip: "b" },
      { id: "fifth", clip: "b" },
    ],
  });
  assert.equal(m.frame(0.1, inputs).length, 2);
  assert.deepEqual(m.state()!.layers.map(l => l.id), ["hand", "face"]);
  assert.ok(diagnostics.some(msg => msg.includes("at most 4")));
  assert.ok(diagnostics.some(msg => msg.includes("duplicate")));
  assert.ok(diagnostics.some(msg => msg.includes("missing a valid id")));
});

for (const warmViaState of [false, true]) {
  test(`pending base preserves active slot and parameters, then crossfades via ${warmViaState ? "setState" : "frame"}`, async () => {
    const a = await fixture("a", { loop: true, fade: [0, 0.4] });
    const b = await fixture("b", { loop: true, fade: [0, 0] });
    let warm = false;
    const m = createLayeredClipMixer(key => key === "a" ? a : warm ? b : undefined);
    const stateA = { base: { clip: "a", speed: 1, fadeOutMs: 400 } };
    const stateB = { base: { clip: "b", speed: 2, fadeOutMs: 50, fadeInMs: 400, ease: "linear" as const } };
    m.setState(stateA);
    const source = m.frame(0.1, inputs)[0]!;
    for (let i = 0; i < 3; ++i) {
      m.setState(stateA);
      assert.equal(m.frame(0.1, inputs)[0], source, "same identity reuses slot source");
    }
    m.setState(stateB);
    for (let i = 0; i < 3; ++i) {
      m.setState(stateB);
      const frame = m.frame(0.1, inputs);
      assert.equal(frame.length, 1);
      assert.equal(frame[0], source);
      close(frame[0]!.weight, 1);
      close(m.state()!.layers[0]!.speed, 1);
    }
    warm = true;
    if (warmViaState) m.setState(stateB);
    const blend = m.frame(0.1, inputs);
    assert.equal(blend.length, 2);
    assert.equal(blend[0], source);
    close(blend[0]!.weight, 0.75);
    close(blend[1]!.weight, 0.25);
    assert.equal(m.state()!.key, "b");
    close(m.state()!.layers[0]!.speed, 2);
    for (let i = 0; i < 4; ++i) m.frame(0.1, inputs);
    assert.equal(m.frame(0.1, inputs).length, 1);
  });
}

test("pending base can revert to the active identity without reallocating", async () => {
  const a = await fixture("a", { loop: true, fade: [0, 0.4] });
  let warm = false;
  const m = createLayeredClipMixer(key => key === "a" || warm ? a : undefined);
  m.setState({ base: { clip: "a" } });
  const source = m.frame(0.1, inputs)[0]!;
  m.setState({ base: { clip: "b", speed: 3 } });
  m.frame(0.1, inputs);
  m.setState({ base: { clip: "a", speed: 0.5, crossfadeMs: 0 } });
  warm = true;
  const frame = m.frame(0.1, inputs);
  assert.equal(frame.length, 1);
  assert.equal(frame[0], source);
  close(m.state()!.time, 0.25);
  close(m.state()!.layers[0]!.speed, 0.5);
  assert.equal(m.state()!.fadingOut, false);
});

for (const alreadyDone of [false, true]) {
  test(`finishing old one-shot stays visible while pending (already done: ${alreadyDone})`, async () => {
    const a = await fixture("a", { dur: 0.2, fade: [0, 0] });
    const b = await fixture("b", { loop: true, fade: [0, 0] });
    let warm = false;
    const m = createLayeredClipMixer(key => key === "a" ? a : warm ? b : undefined);
    m.setState({ base: { clip: "a" } });
    const source = m.frame(0.1, inputs)[0]!;
    if (alreadyDone) m.frame(0.1, inputs);
    m.setState({ base: { clip: "b", crossfadeMs: 200 } });
    for (let i = 0; i < 4; ++i) {
      const frame = m.frame(0.1, inputs);
      assert.equal(frame.length, 1);
      assert.equal(frame[0], source);
      close(frame[0]!.weight, 1);
    }
    warm = true;
    const blend = m.frame(0.1, inputs);
    assert.equal(blend.length, 2);
    close(blend[0]!.weight, 0.5);
    close(blend[1]!.weight, 0.5);
    m.frame(0.1, inputs);
    assert.equal(m.frame(0.1, inputs).length, 1);
    assert.equal(m.state()!.key, "b");
    assert.equal(m.state()!.layers[0]!.finished, false);
  });
}

test("pending base freezes natural fade and reanchors replacement crossfade", async () => {
  const a = await fixture("a", { dur: 0.2, fade: [0, 0.4] });
  const b = await fixture("b", { loop: true, fade: [0, 0] });
  let warm = false;
  const m = createLayeredClipMixer(key => key === "a" ? a : warm ? b : undefined);
  m.setState({ base: { clip: "a" } });
  m.frame(0.1, inputs);
  m.frame(0.1, inputs);
  close(m.frame(0.1, inputs)[0]!.weight, 0.75);
  m.setState({ base: { clip: "b", crossfadeMs: 200 } });
  for (let i = 0; i < 4; ++i) {
    const frame = m.frame(0.1, inputs);
    assert.equal(frame.length, 1);
    close(frame[0]!.weight, 0.75);
  }
  warm = true;
  const blend = m.frame(0.1, inputs);
  assert.equal(blend.length, 2);
  close(blend[0]!.weight, 0.375);
  close(blend[1]!.weight, 0.5);
  m.frame(0.1, inputs);
  assert.equal(m.frame(0.1, inputs).length, 1);
  assert.equal(m.state()!.key, "b");
});

test("reverting pending replacement releases temporary one-shot hold", async () => {
  const a = await fixture("a", { dur: 0.2, fade: [0, 0] });
  const m = createLayeredClipMixer(key => key === "a" ? a : undefined);
  m.setState({ base: { clip: "a" } });
  m.frame(0.1, inputs);
  m.setState({ base: { clip: "b" } });
  for (let i = 0; i < 4; ++i) assert.equal(m.frame(0.1, inputs).length, 1);
  assert.equal(m.state()!.holding, true);
  m.setState({ base: { clip: "a" } });
  assert.equal(m.state()!.holding, false);
  m.frame(0.1, inputs);
  assert.equal(m.frame(0.1, inputs).length, 0);
  assert.equal(m.state()!.layers[0]!.finished, true);
});

test("oversized replacement preserves old base; fitting replacement can evict its old base", async () => {
  const a: Program = { ...await fixture("a", { loop: true, fade: [0, 0] }), expandedInstances: 20 };
  const b: Program = { ...await fixture("b", { loop: true, fade: [0, 0] }), expandedInstances: 33 };
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(key => key === "a" ? a : b, { onDiagnostic: msg => diagnostics.push(msg) });
  m.setState({ base: { clip: "a" } });
  const source = m.frame(0.1, inputs)[0]!;
  m.setState({ base: { clip: "b" } });
  for (let i = 0; i < 3; ++i) {
    const frame = m.frame(0.1, inputs);
    assert.equal(frame.length, 1);
    assert.equal(frame[0], source);
    close(frame[0]!.weight, 1);
  }
  assert.equal(diagnostics.length, 1);
  b.expandedInstances = 20;
  m.frame(0.1, inputs);
  assert.equal(m.frame(0.1, inputs).length, 1);
  assert.equal(m.state()!.key, "b");
});
