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
