import assert from "node:assert/strict";
import { test } from "node:test";
import { compileClosure } from "../companion-clip-v2/compile.ts";
import { loadClipClosure } from "../companion-clip-v2/closure.ts";
import { createLayeredClipMixer } from "../companion-clip-v2/layered-mixer.ts";
import { createPlayer } from "../companion-clip-v2/player.ts";
import { DIRECTED_OVERLAY_ID, adaptLegacyBeat, beatToMixerState, createLegacyAdapter, liveBeatActionKey } from "./legacy-adapter.ts";
import type { LegacyBeat } from "./legacy-adapter.ts";

const inputs = { anchor: () => undefined };

async function fixture(key: string, header = {}, steps: unknown[][] = [["bone", "head", 20, 0, 0]]) {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 1.2, fade: [0.22, 0.22], ...header, steps });
  return compileClosure(await loadClipClosure(key, (source, ref) => source === "v2" && ref === key ? raw : undefined));
}

function close(actual: number, expected: number) {
  assert.ok(Math.abs(actual - expected) < 1e-8, `${actual} != ${expected}`);
}

test("liveBeatActionKey selects clip then gesture and ignores pose", () => {
  assert.equal(liveBeatActionKey({ clip: "pack_wave", gesture: "wave", pose: "stand" }), "pack_wave");
  assert.equal(liveBeatActionKey({ gesture: "wave", pose: "stand" }), "wave");
  assert.equal(liveBeatActionKey({ pose: "stand" }), "");
  assert.equal(liveBeatActionKey({ clip: "", gesture: "", pose: "typing" }), "");
  assert.equal(liveBeatActionKey(null), "");
  assert.equal(liveBeatActionKey(undefined), "");
});

test("pose: stand beat with no clip or gesture omits base so passive sentinel and desk reach stay", () => {
  const actions = new Map([["wave", "std:motion/wave"]]);
  const liveResolver = (beat: LegacyBeat) => {
    const key = liveBeatActionKey(beat);
    return key ? actions.get(key) ?? null : null;
  };
  const state = adaptLegacyBeat({ pose: "stand", expression: "focused", gaze: "scan" }, liveResolver);
  assert.equal("base" in state, false);
  assert.equal(state.expression, "focused");
  assert.equal(state.gaze, "scan");

  const withPassive = adaptLegacyBeat(
    { pose: "stand", expression: "idle", gaze: "cursor" },
    liveResolver,
    { passiveClip: "std:motion/idle" },
  );
  assert.deepEqual(withPassive, {
    base: { clip: "std:motion/idle" },
    expression: "idle",
    gaze: "cursor",
  });
});

test("injected Studio-style resolver resolves pose fallback independently of live resolver", () => {
  const aliases: Record<string, string> = { stand: "std:pose/idle-relaxed", typing: "std:motion/laptop_work" };
  const studioResolver = (beat: LegacyBeat) => {
    for (const name of [beat.clip, beat.gesture, beat.pose]) {
      if (!name) continue;
      if (aliases[name]) return aliases[name];
    }
    return null;
  };
  const adapter = createLegacyAdapter(studioResolver);
  const state = adapter.adapt({ pose: "stand", expression: "happy", gaze: "camera" });
  assert.deepEqual(state, {
    base: { clip: "std:pose/idle-relaxed" },
    expression: "happy",
    gaze: "camera",
  });
  assert.equal(beatToMixerState, adaptLegacyBeat);
});

test("adapted base keeps clip-default fades and propagates valid seq and object loop hints", () => {
  const state = adaptLegacyBeat(
    { gesture: "wave", expression: "happy", gaze: "cursor", seq: 4 },
    () => ({ clip: "std:motion/wave", loop: false }),
  );
  assert.equal(state.base?.fadeInMs, undefined);
  assert.equal(state.base?.fadeOutMs, undefined);
  assert.equal(state.base?.crossfadeMs, undefined);
  assert.equal(state.base?.ease, undefined);
  assert.deepEqual(state, {
    base: { clip: "std:motion/wave", loop: false, seq: 4 },
    expression: "happy",
    gaze: "cursor",
  });

  const fromOptSeq = adaptLegacyBeat(
    { gesture: "wave", seq: -1 },
    () => "wave",
    { seq: 7 },
  );
  assert.deepEqual(fromOptSeq, { base: { clip: "wave", seq: 7 } });

  const empty = adaptLegacyBeat(null, () => "unused");
  assert.deepEqual(empty, {});
});

test("legacy beat sequence via adaptLegacyBeat + createLayeredClipMixer matches createPlayer weights", async () => {
  const wave = await fixture("wave", { dur: 1.0, fade: [0.22, 0.22] });
  const cheer = await fixture("cheer", { dur: 1.0, fade: [0.22, 0.22] });
  const programs = new Map([["wave", wave], ["cheer", cheer]]);
  const liveResolver = (beat: LegacyBeat) => {
    const key = liveBeatActionKey(beat);
    return key && programs.has(key) ? key : null;
  };

  const old = createPlayer();
  const mixer = createLayeredClipMixer(key => programs.get(key));

  // Step 1: wave beat starts.
  const tok1 = {};
  const s1 = adaptLegacyBeat({ gesture: "wave", expression: "happy" }, liveResolver);
  old.play(wave, { token: tok1 });
  mixer.setState(s1, { token: tok1 });
  for (let i = 0; i < 4; ++i) {
    const a = old.frame(0.1, inputs);
    const b = mixer.frame(0.1, inputs);
    assert.equal(b.length, a.length);
    for (let j = 0; j < a.length; ++j) close(b[j]!.weight, a[j]!.weight);
  }

  // Step 2: cheer beat replaces wave with clip-default crossfade.
  const tok2 = {};
  const s2 = adaptLegacyBeat({ gesture: "cheer", expression: "excited" }, liveResolver);
  old.play(cheer, { token: tok2 });
  mixer.setState(s2, { token: tok2 });
  for (let i = 0; i < 5; ++i) {
    const a = old.frame(0.1, inputs);
    const b = mixer.frame(0.1, inputs);
    assert.equal(b.length, a.length);
    for (let j = 0; j < a.length; ++j) close(b[j]!.weight, a[j]!.weight);
  }

  // Step 3: stand beat (no clip/gesture) clears active action clip with clip-default fade-out.
  const s3 = adaptLegacyBeat({ pose: "stand", expression: "idle" }, liveResolver);
  assert.equal("base" in s3, false);
  old.stop();
  mixer.setState(s3, { token: undefined });
  for (let i = 0; i < 5; ++i) {
    const a = old.frame(0.1, inputs);
    const b = mixer.frame(0.1, inputs);
    assert.equal(b.length, a.length);
    for (let j = 0; j < a.length; ++j) close(b[j]!.weight, a[j]!.weight);
  }
  assert.equal(mixer.state(), null);
  assert.equal(old.state(), null);
});

test("directed section, overlay and sequence map through an explicit live overlay resolver", () => {
  const calls: string[] = [];
  const state = adaptLegacyBeat({ clip: "body", section: "peak", overlay: "wave", overlaySeq: 12 }, () => "pack:body", {
    resolveOverlay(key) { calls.push(key); return "pack:" + key; },
  });
  assert.deepEqual(calls, ["wave"]);
  assert.deepEqual(state, { base: { clip: "pack:body", section: "peak" },
    overlays: [{ id: DIRECTED_OVERLAY_ID, clip: "pack:wave", seq: 12 }] });
  assert.equal(DIRECTED_OVERLAY_ID, "directed");
  assert.deepEqual(adaptLegacyBeat({ overlay: "wave", section: "peak" }, () => null,
    { resolveOverlay: () => "pack:wave" }), { overlays: [{ id: "directed", clip: "pack:wave" }] });
});

test("overlay lookup is opt-in, falsy resolutions omit it, and invalid seq is omitted", () => {
  assert.deepEqual(adaptLegacyBeat({ overlay: "wave" }, () => null), {});
  for (const resolved of [null, undefined, ""]) {
    assert.deepEqual(adaptLegacyBeat({ overlay: "wave" }, () => null, { resolveOverlay: () => resolved }), {});
  }
  for (const overlaySeq of [undefined, NaN, Infinity, -1, 1.5, Number.MAX_SAFE_INTEGER + 1]) {
    assert.deepEqual(adaptLegacyBeat({ overlay: "wave", overlaySeq }, () => null, { resolveOverlay: () => "wave" }),
      { overlays: [{ id: "directed", clip: "wave" }] });
  }
  for (const overlaySeq of [0, Number.MAX_SAFE_INTEGER]) {
    assert.equal(adaptLegacyBeat({ overlay: "wave", overlaySeq }, () => null,
      { resolveOverlay: () => "wave" }).overlays![0]!.seq, overlaySeq);
  }
});

test("non-string or empty direction fields are ignored without calling overlay lookup", () => {
  for (const value of ["", undefined, null, 5, {}, []]) {
    const beat = { clip: "body", section: value, overlay: value } as unknown as LegacyBeat;
    const state = adaptLegacyBeat(beat, () => "body", { resolveOverlay() { assert.fail("invalid overlay lookup"); } });
    assert.deepEqual(state, { base: { clip: "body" } });
  }
  const adapter = createLegacyAdapter(() => "body");
  assert.equal(adapter.adapt({ section: "peak", overlay: "wave", overlaySeq: 3 },
    { resolveOverlay: () => "wave" }).overlays![0]!.seq, 3);
});
