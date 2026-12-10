import assert from "node:assert/strict";
import { test } from "node:test";
import { compileClosure } from "./compile.ts";
import type { Program } from "./compile.ts";
import { loadClipClosure } from "./closure.ts";
import { createLayeredClipMixer } from "./layered-mixer.ts";
import type { LayeredClipMixer } from "./layered-mixer.ts";
import { adaptLegacyBeat, DIRECTED_OVERLAY_ID } from "../companion-state-machine/legacy-adapter.ts";
import type { MixerOverlay } from "../companion-state-machine/types.ts";

const inputs = { anchor: () => undefined };
async function fixture(key: string, header = {}, steps: unknown[][] = [["bone", "head", 20, 0, 0]]) {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 2, loop: true, fade: [0, 0.2], ...header, steps });
  return compileClosure(await loadClipClosure(key, (source, ref) => source === "v2" && ref === key ? raw : undefined));
}
const directed: MixerOverlay = { id: DIRECTED_OVERLAY_ID, clip: "direct", seq: 1 };
function scripts(fourth: Partial<MixerOverlay> = {}): MixerOverlay[] {
  return [0, 1, 2, 3].map(i => ({ id: "script" + i, clip: "s" + i, ...(i === 3 ? fourth : {}) }));
}
function layer(m: LayeredClipMixer, id = "script3") {
  return m.state()?.layers.find(l => l.id === id);
}
function close(actual: number, expected: number) {
  assert.ok(Math.abs(actual - expected) < 1e-8, `${actual} != ${expected}`);
}
function tick(m: LayeredClipMixer, count: number, dt = 0.1) {
  for (let i = 0; i < count; ++i) m.frame(dt, inputs);
}

test("directed clip and section override a script base through the public adapter", async () => {
  const base = await fixture("script");
  const body = await fixture("body", { loop: false }, [
    ["bone", "head", 20, 0, 0], ["at", 0.5], ["mark", "peak"], ["at", 1], ["mark", "end"],
  ]);
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(key => key === "body" ? body : base, { onDiagnostic: msg => diagnostics.push(msg) });
  m.setState({ base: { clip: "script" } });
  tick(m, 1);
  const adapted = adaptLegacyBeat({ clip: "body", section: "peak" }, beat => beat.clip);
  m.setState({ base: { clip: "script" }, ...adapted });
  tick(m, 1);
  assert.equal(layer(m, "base")!.clip, "body");
  close(layer(m, "base")!.time, 0.6);
  m.setState(adaptLegacyBeat({ clip: "body", section: "unknown" }, beat => beat.clip));
  tick(m, 1);
  close(layer(m, "base")!.time, 0.1);
  assert.ok(diagnostics.some(msg => msg.includes('section "unknown"')));
});

test("directed draws last regardless of input position and remains last during its omitted fade", async () => {
  const p = await fixture("p");
  const m = createLayeredClipMixer(() => p);
  const overlays = [{ id: "one", clip: "p" }, { id: "two", clip: "p" }];
  m.setState({ overlays: [{ ...directed, clip: "p" }, ...overlays] });
  const first = m.frame(0.1, inputs);
  assert.equal(first.length, 3);
  assert.deepEqual(m.state()!.layers.map(l => l.id), ["one", "two", "directed"]);
  const directedSource = first[2];
  m.setState({ overlays });
  const fading = m.frame(0.1, inputs);
  assert.equal(fading[fading.length - 1], directedSource);
  close(fading[fading.length - 1]!.weight, 0.5);
  assert.equal(layer(m, "directed")!.fadingOut, true);
  m.frame(0.1, inputs);
  assert.equal(layer(m, "directed"), undefined);
});

test("fourth script slot yields to directed, fades out, and a loop fades back at its running time", async () => {
  const p = await fixture("p");
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(() => p, { onDiagnostic: msg => diagnostics.push(msg) });
  const script = scripts({ fadeInMs: 200 });
  m.setState({ overlays: script });
  tick(m, 3);
  const original = m.frame(0.1, inputs)[3];
  m.setState({ overlays: [...script, directed] });
  let frame = m.frame(0.1, inputs);
  assert.equal(frame.length, 5, "four active overlays plus displaced fading tail");
  assert.equal(frame[0], original);
  close(frame[0]!.weight, 0.5);
  assert.deepEqual(m.state()!.layers.filter(l => !l.fadingOut).map(l => l.id), ["script0", "script1", "script2", "directed"]);
  tick(m, 3);
  assert.equal(layer(m), undefined, "hidden memory has no visible slot");
  m.setState({ overlays: script });
  frame = m.frame(0.1, inputs);
  assert.equal(frame[3], original, "reuse the original playback, never restart it");
  close(layer(m)!.time, 0.9);
  close(layer(m)!.weight, 0.5);
  assert.equal(layer(m)!.fadingOut, false);
  m.frame(0.1, inputs);
  close(layer(m)!.weight, 1);
  assert.deepEqual(diagnostics, [], "four scripts plus directed is a supported displacement");
});

for (const alreadyFinished of [false, true]) {
  test(`displaced one-shot stays finished (finished before displacement: ${alreadyFinished}) until seq changes`, async () => {
    const loop = await fixture("loop");
    const shot = await fixture("shot", { dur: 0.3, loop: false });
    const m = createLayeredClipMixer(key => key === "shot" ? shot : loop);
    const script = scripts({ clip: "shot", seq: 1 });
    m.setState({ overlays: script });
    tick(m, alreadyFinished ? 7 : 1);
    m.setState({ overlays: [...script, directed] });
    for (let i = 0; i < 8; ++i) {
      m.setState({ overlays: [...script, directed] });
      tick(m, 1);
    }
    m.setState({ overlays: script });
    tick(m, 1);
    assert.equal(layer(m)!.finished, true);
    assert.equal(layer(m)!.weight, 0);
    for (let i = 0; i < 3; ++i) {
      m.setState({ overlays: script });
      tick(m, 1);
      assert.equal(layer(m)!.finished, true);
    }
    m.setState({ overlays: scripts({ clip: "shot", seq: 2 }) });
    tick(m, 1);
    close(layer(m)!.time, 0.1);
    assert.equal(layer(m)!.finished, false);
  });
}

for (const range of [{}, { section: "part" }, { startSec: 0.5, endSec: 1.5 }]) {
  test(`displaced one-shot resumes elapsed time within its span: ${JSON.stringify(range)}`, async () => {
    const loop = await fixture("loop");
    const shot = await fixture("shot", { loop: false }, [
      ["bone", "head", 20, 0, 0], ["at", 0.5], ["mark", "part"], ["at", 1.5], ["mark", "next"],
    ]);
    const m = createLayeredClipMixer(key => key === "shot" ? shot : loop);
    const script = scripts({ clip: "shot", seq: 1, ...range });
    m.setState({ overlays: script });
    tick(m, 1);
    m.setState({ overlays: [...script, directed] });
    tick(m, 3);
    m.setState({ overlays: script });
    tick(m, 1);
    close(layer(m)!.time, "section" in range || "startSec" in range ? 1 : 0.5);
    assert.equal(layer(m)!.finished, false);
  });
}

test("section one-shot that would finish while displaced stays finished", async () => {
  const p = await fixture("p", {}, [["bone", "head", 20, 0, 0], ["at", 0.5], ["mark", "end"]]);
  const m = createLayeredClipMixer(() => p);
  const script = scripts({ startSec: 0.1, endSec: 0.5, seq: 1 });
  m.setState({ overlays: script });
  tick(m, 1);
  m.setState({ overlays: [...script, directed] });
  tick(m, 6);
  m.setState({ overlays: script });
  tick(m, 1);
  assert.equal(layer(m)!.finished, true);
  close(layer(m)!.time, 0.5);
});

for (const changed of [{ seq: 2 }, { clip: "other" }, { section: "part" }, { startSec: 0.5, endSec: 1.5 }]) {
  test(`identity changed while displaced drops old playback: ${JSON.stringify(changed)}`, async () => {
    const p = await fixture("p", {}, [["bone", "head", 20, 0, 0], ["at", 0.5], ["mark", "part"]]);
    const m = createLayeredClipMixer(() => p);
    const original = scripts({ seq: 1 });
    m.setState({ overlays: original });
    tick(m, 1);
    m.setState({ overlays: [...original, directed] });
    tick(m, 4);
    const replacement = scripts({ seq: 1, ...changed });
    m.setState({ overlays: [...replacement, directed] });
    tick(m, 1);
    m.setState({ overlays: replacement });
    tick(m, 1);
    close(layer(m)!.time, "section" in changed || "startSec" in changed ? 0.6 : 0.1);
    assert.equal(layer(m)!.finished, false);
  });
}

test("script removal while displaced retires normally and reintroduction plays fresh", async () => {
  const p = await fixture("p");
  const m = createLayeredClipMixer(() => p);
  const script = scripts();
  m.setState({ overlays: script });
  tick(m, 1);
  m.setState({ overlays: [...script, directed] });
  tick(m, 3);
  m.setState({ overlays: [...script.slice(0, 3), directed] });
  tick(m, 1);
  m.setState({ overlays: script });
  tick(m, 1);
  close(layer(m)!.time, 0.1);
});

for (const initiallyWarm of [true, false]) {
  test(`budget refuses last script instead of directed (directed initially warm: ${initiallyWarm})`, async () => {
    const p: Program = { ...await fixture("p"), expandedInstances: 8 };
    let warm = initiallyWarm;
    const diagnostics: string[] = [];
    const m = createLayeredClipMixer(key => key === "direct" && !warm ? undefined : p,
      { onDiagnostic: msg => diagnostics.push(msg) });
    const overlays = scripts().slice(0, 3);
    m.setState({ base: { clip: "base" }, overlays });
    tick(m, 1);
    assert.ok(layer(m, "script2"));
    m.setState({ base: { clip: "base" }, overlays: [...overlays, directed] });
    warm = true;
    tick(m, 1);
    assert.equal(layer(m, "script2"), undefined);
    assert.ok(layer(m, "directed"));
    assert.deepEqual(m.state()!.layers.map(l => l.id), ["base", "script0", "script1", "directed"]);
    assert.ok(diagnostics.some(msg => msg.includes('refusing layer "script2"')));
    assert.ok(!diagnostics.some(msg => msg.includes('refusing layer "directed"')));
  });
}

test("directed one-shot held at same seq fires once and new seq retriggers", async () => {
  const p = await fixture("direct", { loop: false, dur: 0.2 });
  const m = createLayeredClipMixer(() => p);
  const state = { overlays: [directed] };
  m.setState(state);
  tick(m, 6);
  assert.equal(layer(m, "directed")!.finished, true);
  m.setState(state);
  assert.equal(m.frame(0.1, inputs).length, 0);
  m.setState({ overlays: [{ ...directed, seq: 2 }] });
  assert.equal(m.frame(0.1, inputs).length, 1);
  close(layer(m, "directed")!.time, 0.1);
});

test("script entries beyond four stay truncated even with directed first", async () => {
  const p = await fixture("p");
  const diagnostics: string[] = [];
  const m = createLayeredClipMixer(() => p, { onDiagnostic: msg => diagnostics.push(msg) });
  m.setState({ overlays: [directed, ...scripts(), { id: "fifth", clip: "p" }] });
  tick(m, 1);
  assert.deepEqual(m.state()!.layers.map(l => l.id), ["script0", "script1", "script2", "directed"]);
  assert.ok(diagnostics.some(msg => msg.includes("ignoring excess")));
  m.setState({ overlays: [...scripts(), { id: "fifth", clip: "p" }] });
  tick(m, 3);
  assert.equal(layer(m, "fifth"), undefined);
});

test("displacement survives pool recycling; frames and returning playback reuse their objects", async () => {
  const p = await fixture("p", { fade: [0, 1] });
  const m = createLayeredClipMixer(() => p);
  const script = scripts();
  m.setState({ overlays: script });
  const frame = m.frame(0.1, inputs);
  const displacedSource = frame[3];
  const sourceTracks = displacedSource!.tracks;
  for (let i = 0; i < 12; ++i) {
    const changing = script.map((overlay, index) => index < 3 ? { ...overlay, id: `wave_${i}_${index}` } : overlay);
    m.setState({ overlays: [...changing, directed] });
    const next = m.frame(0.05, inputs);
    assert.equal(next, frame);
    assert.ok(next.length <= 8, "no ninth lane is allocated under churn");
    assert.equal(new Set(m.state()!.layers.map(l => l.id)).size, m.state()!.layers.length);
  }
  m.setState({ overlays: script });
  m.frame(0.1, inputs);
  assert.ok(frame.includes(displacedSource!));
  assert.equal(displacedSource!.tracks, sourceTracks);
  close(layer(m)!.time, 0.8);
  m.stop(true);
  assert.equal(m.frame(0.1, inputs).length, 0);
  m.setState({ overlays: script });
  tick(m, 1);
  close(layer(m)!.time, 0.1);
});

test("base budget growth evicts last script before directed despite its last draw position", async () => {
  const p = await fixture("p");
  const light: Program = { ...p, expandedInstances: 4 };
  const heavy: Program = { ...p, expandedInstances: 16 };
  const overlay: Program = { ...p, expandedInstances: 8 };
  const m = createLayeredClipMixer(key => key === "light" ? light : key === "heavy" ? heavy : overlay);
  const overlays = [...scripts().slice(0, 3), directed];
  m.setState({ base: { clip: "light" }, overlays });
  tick(m, 1);
  assert.deepEqual(m.state()!.layers.map(l => l.id), ["base", "script0", "script1", "directed"]);
  m.setState({ base: { clip: "heavy" }, overlays });
  tick(m, 1);
  assert.deepEqual(m.state()!.layers.map(l => l.id), ["base", "script0", "directed"]);
});

test("budget may remove the displaced fade without losing its running one-shot memory", async () => {
  const p = await fixture("p");
  const loop: Program = { ...p, expandedInstances: 8 };
  const shot: Program = { ...await fixture("shot", { loop: false, dur: 0.4 }), expandedInstances: 8 };
  const m = createLayeredClipMixer(key => key === "shot" ? shot : loop);
  const script = scripts({ clip: "shot", seq: 1 });
  m.setState({ overlays: script });
  tick(m, 1);
  m.setState({ overlays: [...script, directed] });
  tick(m, 6);
  assert.equal(layer(m), undefined);
  m.setState({ overlays: script });
  tick(m, 1);
  assert.equal(layer(m)!.finished, true);
});

test("a returning overlay during its omitted fade keeps its clock and resumes only once", async () => {
  const p = await fixture("p", { fade: [0, 1] });
  const m = createLayeredClipMixer(() => p);
  const script = scripts();
  m.setState({ overlays: script });
  const original = m.frame(0.1, inputs)[3];
  m.setState({ overlays: [...script, directed] });
  tick(m, 1);
  m.setState({ overlays: script });
  const frame = m.frame(0.1, inputs);
  assert.equal(frame.filter(source => source === original).length, 1);
  close(layer(m)!.time, 0.3);
});

test("displaced clocks freeze while suspended and return without replaying hidden marks", async () => {
  const p = await fixture("p", {}, [
    ["bone", "head", 20, 0, 0], ["at", 0.4], ["mark", "hidden"], ["at", 0.8], ["mark", "after"],
  ]);
  const marks: string[] = [];
  const m = createLayeredClipMixer(() => p, { onMark: (name, clip) => marks.push(clip + ":" + name) });
  const script = scripts();
  m.setState({ overlays: script });
  tick(m, 1);
  m.setState({ overlays: [...script, directed] });
  tick(m, 5);
  m.suspend(true);
  tick(m, 10);
  m.suspend(false);
  m.setState({ overlays: script });
  tick(m, 1);
  close(layer(m)!.time, 0.7);
  assert.equal(marks.filter(mark => mark === "s3:hidden").length, 0);
  tick(m, 2);
  assert.equal(marks.filter(mark => mark === "s3:after").length, 1);
});
