import { test } from "node:test";
import assert from "node:assert/strict";
import { captureSequence } from "./sequence-capture.ts";
import type { SequenceRequest } from "./sequence-capture.ts";
import { captureFixture, captureObject, traceHumanoid } from "./capture-fixture.test.ts";
import { TRACE_COLORS, TRACE_GHOST_ALPHA } from "./skeletal-trace-render.ts";
import { mountStudioCapture, readCaptureTraceMode, STUDIO_CAPTURE_TRACE_STORAGE_KEY, writeCaptureTraceMode } from "./capture-controller.ts";
import type { StudioBridge } from "./bridge.ts";

const labels = ["Current", "Front", "Side", "Top", "No Props"] as const;
const BONES = ["hips", "spine", "chest", "neck", "head", "leftUpperArm", "leftLowerArm", "leftHand", "rightUpperArm", "rightLowerArm", "rightHand"];
/** Workspace stand-in: begin() pauses, restore() resets; evaluate() moves the humanoid. */
function traced(durationSec = 3) {
  const f = captureFixture(), evaluated: number[] = [];
  const state = { playing: true, playTime: 7, begun: 0 }, before = { ...state, begun: 1 };
  let time = 0;
  f.input.humanoid = traceHumanoid(BONES, name => {
    const side = name.startsWith("left") ? 1 : name.startsWith("right") ? -1 : 0;
    return [side * .3 + .1 * Math.sin(time), (BONES.indexOf(name) - 5) * .05, 0];
  });
  const evaluator = { durationSec,
    begin() { state.begun++; state.playing = false; return () => Object.assign(state, { playing: true, playTime: 7 }); },
    evaluate(t: number) { time = t; evaluated.push(t); state.playTime = t; f.input.helpers[0]!.visible = true; } };
  return { f, evaluated, state, before, evaluator };
}
const steps = (start: number, end: number, n: number) => Array.from({ length: n + 1 }, (_, i) => i === n ? end : start + (end - start) * i / n);

for (const fail of [false, true]) test("frames trace: one transaction, tiles x angles renders, evaluation order, restore: failure=" + fail, async () => {
  const { f, evaluated, state, before, evaluator } = traced();
  if (fail) f.fail(3);
  const request: SequenceRequest = { frames: 3, overlay: "skeletal_trace", traceSteps: 4 };
  const promise = captureSequence(f.input, { labels, hideProps: true, document: f.doc, evaluator, ...request });
  if (fail) await assert.rejects(promise, /render failed/);
  else {
    const result = await promise;
    assert.equal(f.renders, 6, "3 tiles x front_side angles; sub-steps never render");
    assert.deepEqual(evaluated, [1, ...steps(0, 1, 4), ...steps(1, 2, 4), ...steps(2, 3, 4)]);
    assert.deepEqual(result.frameTimesS, [1, 2, 3]); assert.equal(result.overlay, "skeletal_trace");
    assert.equal(result.mode, "sequence"); assert.equal(result.view, "front_side"); assert.equal(result.note, undefined);
    assert.ok(f.labels[0]!.includes("skeletal_trace · 4 steps"));
    assert.ok(f.labels.includes("#01  0.00s → 1.00s · Front") && f.labels.includes("#03  2.00s → 3.00s · Side"));
    assert.equal(f.ops.filter(op => op.op === "image" && op.alpha === TRACE_GHOST_ALPHA).length, 6);
    for (const color of [TRACE_COLORS.left, TRACE_COLORS.right, TRACE_COLORS.center]) assert.ok(f.ops.some(op => op.color === color));
  }
  f.restored(); assert.equal(f.disposed, 1); assert.deepEqual(state, before);
});

const restoredBeforeEncode = (f: ReturnType<typeof captureFixture>, check: () => void) => ({ createElement(tag: string) {
  const canvas = f.doc.createElement(tag as "canvas"), toBlob = canvas.toBlob.bind(canvas);
  canvas.toBlob = (cb, mime) => { check(); toBlob(cb, mime); };
  return canvas;
} }) as Pick<Document, "createElement">;
for (const [playheadS, start, end] of [[1, .75, 1], [0, 0, .25]] as const) test("single-frame quad trace evaluates inside begin()/restore at " + playheadS, async () => {
  const { f, evaluated, state, before, evaluator } = traced(2);
  let firstRenderEval: number | undefined, encoded = false;
  const render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { firstRenderEval ??= evaluated.at(-1); render(scene, camera); };
  const document = restoredBeforeEncode(f, () => { assert.deepEqual(state, before, "workspace restored before PNG encoding"); encoded = true; });
  const result = await captureSequence(f.input, { labels, hideProps: true, document, evaluator, playheadS, overlay: "skeletal_trace" });
  assert.equal(state.begun, 1); assert.equal(encoded, true); assert.equal(f.renders, 4);
  assert.deepEqual(evaluated, steps(start, end, 12)); assert.equal(firstRenderEval, end);
  assert.equal(result.mode, "single"); assert.equal(result.view, "quad"); assert.equal(result.height, 1024);
  assert.deepEqual(result.frameTimesS, [end]); assert.equal(result.overlay, "skeletal_trace");
  assert.match(result.captions![0]!.text, new RegExp(start.toFixed(2) + "s → " + end.toFixed(2) + "s · skeletal_trace · 12 steps"));
  assert.equal(f.ops.filter(op => op.op === "image" && op.alpha === TRACE_GHOST_ALPHA).length, 4);
  f.restored();
});

test("single-frame explicit view trace uses the sequence layout inside the transaction", async () => {
  const { f, evaluated, state, before, evaluator } = traced(2);
  const result = await captureSequence(f.input, { labels, hideProps: true, document: f.doc, evaluator, playheadS: 1, view: "front", overlay: "skeletal_trace", traceSteps: 4, traceBones: "full" });
  assert.equal(f.renders, 1); assert.equal(result.height, 528); assert.equal(result.overlay, "skeletal_trace");
  assert.deepEqual(evaluated, [1, ...steps(.75, 1, 4)]); assert.deepEqual(state, before);
  assert.ok(f.labels.includes("#01  0.75s → 1.00s · Front")); f.restored();
});
for (const quad of [true, false]) test("trace sampling enrolling late-created coffee hides and restores it: quad=" + quad, async () => {
  const f = captureFixture();
  const coffee = captureObject({ isMesh: true }), badge = captureObject({ isMesh: true });
  const inventory = [...f.input.props, badge];
  f.input.props = inventory; f.input.getProps = () => inventory;
  let time = 0, created = false;
  f.input.humanoid = traceHumanoid(BONES, name => [0, (BONES.indexOf(name) - 5) * .05 + time, 0]);
  const evaluator = { durationSec: 2,
    begin: () => () => {},
    evaluate(t: number) { time = t; if (!created) { created = true; inventory.push(coffee); } coffee.visible = true; } };
  const seen: boolean[][] = [], render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { seen.push([coffee.visible, badge.visible]); render(scene, camera); };
  const request = quad
    ? { labels, hideProps: true, document: f.doc, evaluator, playheadS: 0, overlay: "skeletal_trace" as const }
    : { labels, hideProps: true, document: f.doc, evaluator, frames: 3, overlay: "skeletal_trace" as const, traceSteps: 4 };
  const result = await captureSequence(f.input, request);
  assert.equal(result.overlay, "skeletal_trace"); assert.equal(created, true);
  assert.equal(seen.length, quad ? 4 : 6);
  assert.ok(seen.every(([coffeeVisible, badgeVisible]) => !coffeeVisible && !badgeVisible), "coffee created during trace sampling is hidden for every render");
  assert.equal(coffee.visible, true, "coffee restored to its discovered visibility");
  assert.equal(badge.visible, true); f.restored();
});

test("trace degrades to ordinary capture with the exact skip note", async () => {
  const none = captureFixture();
  const quad = await captureSequence(none.input, { labels, hideProps: true, document: none.doc, overlay: "skeletal_trace" });
  assert.equal(quad.note, "skeletal_trace skipped: no evaluable clip selected"); assert.equal(quad.overlay, undefined);
  const other = captureFixture();
  const multi = await captureSequence(other.input, { labels, hideProps: true, document: other.doc, frames: 3, overlay: "skeletal_trace" });
  assert.equal(multi.note, "no evaluable clip selected; captured the current pose; skeletal_trace skipped: no evaluable clip selected");
  assert.equal(multi.mode, "single"); assert.equal(multi.overlay, undefined);
  const { f, evaluated, evaluator } = traced(2);
  f.input.humanoid = undefined;
  const plain = await captureSequence(f.input, { labels, hideProps: true, document: f.doc, evaluator, frames: 2, overlay: "skeletal_trace" });
  assert.equal(plain.note, "skeletal_trace skipped: humanoid unavailable"); assert.equal(plain.overlay, undefined);
  assert.equal(plain.mode, "sequence"); assert.deepEqual(evaluated, [0, 2]); assert.equal(f.renders, 4);
  assert.ok(!f.ops.some(op => op.alpha === TRACE_GHOST_ALPHA)); f.restored();
});

function traceButton(trace: string) {
  const attrs = new Map<string, string>(), classes = new Set<string>(trace === "off" ? ["rs-on"] : []);
  const el = Object.assign(new EventTarget(), {
    disabled: false,
    dataset: { captureTrace: trace },
    classList: {
      toggle(name: string, force?: boolean) { if (force ?? !classes.has(name)) classes.add(name); else classes.delete(name); },
      contains(name: string) { return classes.has(name); },
    },
    setAttribute(k: string, v: string) { attrs.set(k, v); },
    getAttribute(k: string) { return attrs.get(k) ?? null; },
  });
  attrs.set("aria-pressed", String(trace === "off"));
  return el;
}

function captureMountFixture(store: Map<string, string>, throwStorage = false) {
  const f = captureFixture();
  const boneCalls = new Map<string, number>();
  const allBones = [...BONES, "leftIndexProximal", "rightIndexProximal"];
  const baseHumanoid = traceHumanoid(allBones, name => [name.startsWith("left") ? .3 : -.3, .5, 0]);
  f.input.humanoid = {
    getNormalizedBoneNode(name: string) {
      boneCalls.set(name, (boneCalls.get(name) ?? 0) + 1);
      return baseHumanoid.getNormalizedBoneNode(name);
    },
  };
  let evalBegins = 0;
  const evaluator = {
    durationSec: 2,
    begin() { evalBegins++; return () => {}; },
    evaluate() {},
  };
  const buttons = {
    main: Object.assign(new EventTarget(), { disabled: false }),
    withProps: Object.assign(new EventTarget(), { disabled: false }),
    noProps: Object.assign(new EventTarget(), { disabled: false }),
    off: traceButton("off"),
    key: traceButton("key"),
    full: traceButton("full"),
  };
  const seg = { querySelectorAll: () => [buttons.off, buttons.key, buttons.full] };
  const posts: unknown[] = [];
  const frame = {
    hidden: false, src: "https://studio.test/chat",
    contentWindow: { postMessage: (msg: unknown, _origin: string, ports?: MessagePort[]) => { posts.push(msg); ports?.[0]?.postMessage(true); } },
    getAttribute: () => frame.src,
    contentDocument: { getElementById: () => ({}) },
  };
  const localStorage = {
    getItem(k: string) { if (throwStorage) throw new Error("blocked"); return store.get(k) ?? null; },
    setItem(k: string, v: string) { if (throwStorage) throw new Error("blocked"); store.set(k, v); },
  };
  const doc = Object.assign(new EventTarget(), f.doc, {
    defaultView: { localStorage },
    getElementById(id: string) {
      if (id === "btnQuadCapture") return buttons.main;
      if (id === "btnQuadCaptureWithProps") return buttons.withProps;
      if (id === "btnQuadCaptureNoProps") return buttons.noProps;
      if (id === "segCaptureTrace") return seg;
      if (id === "studioChat") return frame;
      if (id === "studioAgentStatus") return { dataset: { state: "idle" } };
      return null;
    },
  }) as unknown as Document;
  const bridge = {
    state: { packInfo: { id: "p" }, playTime: 1 },
    getSelectedItem: () => null,
    stage: { getCaptureInputs: () => f.input },
  } as unknown as StudioBridge;
  return { f, boneCalls, evaluator, buttons, posts, doc, bridge, getEvalBegins: () => evalBegins };
}

test("capture trace preference defaults to off and persists key/full in localStorage", () => {
  const store = new Map<string, string>();
  const okDoc = { defaultView: { localStorage: { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => { store.set(k, v); } } } } as unknown as Document;
  assert.equal(readCaptureTraceMode(okDoc), "off");
  store.set(STUDIO_CAPTURE_TRACE_STORAGE_KEY, "invalid");
  assert.equal(readCaptureTraceMode(okDoc), "off");
  assert.equal(writeCaptureTraceMode("key", okDoc), true);
  assert.equal(store.get(STUDIO_CAPTURE_TRACE_STORAGE_KEY), "key");
  assert.equal(readCaptureTraceMode(okDoc), "key");
  assert.equal(writeCaptureTraceMode("full", okDoc), true);
  assert.equal(readCaptureTraceMode(okDoc), "full");
  const blockedDoc = { defaultView: { localStorage: { getItem() { throw new Error("denied"); }, setItem() { throw new Error("denied"); } } } } as unknown as Document;
  assert.equal(readCaptureTraceMode(blockedDoc), "off");
  assert.equal(writeCaptureTraceMode("key", blockedDoc), false);
});

test("capture popover three-way selector persists mode and forwards overlay and traceBones", async t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, "location");
  Object.defineProperty(globalThis, "location", { configurable: true, value: { origin: "https://studio.test" } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, "location", previous); else Reflect.deleteProperty(globalThis, "location"); });

  const forms: { url: string; form: FormData }[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    forms.push({ url, form: init.body as FormData });
    return { ok: true, json: async () => ({ captured: true, filename: "0123456789abcdef-1.png", attachment_url: "/att" }) };
  });

  const store = new Map<string, string>();
  const setup = () => {
    const m = captureMountFixture(store);
    const origRender = m.f.input.renderer.render.bind(m.f.input.renderer);
    m.f.input.renderer.render = (scene, camera) => {
      const prop = m.f.input.props[0]!;
      const was = prop.visible;
      prop.visible = false;
      try { origRender(scene, camera); } finally { prop.visible = was; }
    };
    return m;
  };

  // Off (default) -> plain capture without overlay.
  const mOff = setup();
  let capturedCount = 0;
  const cOff = mountStudioCapture(mOff.bridge, {
    replyId: () => "r", prepare: async () => {}, evaluator: () => mOff.evaluator,
    captured: () => { capturedCount++; }, error: err => { throw err; },
  }, mOff.doc);
  assert.equal(cOff.traceMode(), "off");
  assert.equal(mOff.buttons.off.getAttribute("aria-pressed"), "true");
  assert.equal(mOff.buttons.off.classList.contains("rs-on"), true);
  await cOff.manual(false);
  assert.equal(forms.at(-1)!.form.get("overlay"), null);
  assert.equal(mOff.getEvalBegins(), 0);
  mOff.f.restored();

  // Selecting Trace Body updates UI & storage without firing a capture, then forwards traceBones="key".
  mOff.buttons.key.dispatchEvent(new Event("click"));
  assert.equal(capturedCount, 1);
  assert.equal(store.get(STUDIO_CAPTURE_TRACE_STORAGE_KEY), "key");
  assert.equal(mOff.buttons.key.getAttribute("aria-pressed"), "true");
  assert.equal(mOff.buttons.key.classList.contains("rs-on"), true);
  assert.equal(mOff.buttons.off.getAttribute("aria-pressed"), "false");
  assert.equal(mOff.buttons.off.classList.contains("rs-on"), false);

  const mKey = setup();
  let keyDone!: () => void;
  const keyPromise = new Promise<void>(resolve => { keyDone = resolve; });
  const cKey = mountStudioCapture(mKey.bridge, {
    replyId: () => "r", prepare: async () => {}, evaluator: () => mKey.evaluator,
    captured: () => keyDone(), error: err => { throw err; },
  }, mKey.doc);
  assert.equal(cKey.traceMode(), "key");
  assert.equal(mKey.buttons.key.getAttribute("aria-pressed"), "true");
  mKey.buttons.main.dispatchEvent(new Event("click"));
  await keyPromise;
  assert.equal(forms.at(-1)!.form.get("overlay"), "skeletal_trace");
  assert.equal(new URL(forms.at(-1)!.url, "https://studio.test").searchParams.get("hide_props"), "false");
  assert.equal(mKey.getEvalBegins(), 1);
  assert.ok((mKey.boneCalls.get("leftHand") ?? 0) > 1, "key mode samples body bones");
  assert.equal(mKey.boneCalls.get("leftIndexProximal"), 1, "key mode checks presence only and does not sample finger bones");
  mKey.f.restored();

  // Selecting Trace Body+Fingers forwards traceBones="full" via #btnQuadCaptureNoProps.
  mKey.buttons.full.dispatchEvent(new Event("click"));
  assert.equal(store.get(STUDIO_CAPTURE_TRACE_STORAGE_KEY), "full");

  const mFull = setup();
  let fullDone!: () => void;
  const fullPromise = new Promise<void>(resolve => { fullDone = resolve; });
  const cFull = mountStudioCapture(mFull.bridge, {
    replyId: () => "r", prepare: async () => {}, evaluator: () => mFull.evaluator,
    captured: () => fullDone(), error: err => { throw err; },
  }, mFull.doc);
  assert.equal(cFull.traceMode(), "full");
  assert.equal(mFull.buttons.full.getAttribute("aria-pressed"), "true");
  assert.equal(mFull.buttons.full.classList.contains("rs-on"), true);
  mFull.buttons.noProps.dispatchEvent(new Event("click"));
  await fullPromise;
  assert.equal(forms.at(-1)!.form.get("overlay"), "skeletal_trace");
  assert.equal(new URL(forms.at(-1)!.url, "https://studio.test").searchParams.get("hide_props"), "true");
  assert.ok((mFull.boneCalls.get("leftIndexProximal") ?? 0) > 1, "full mode samples finger bones");
  mFull.f.restored();

  // SSE commands without overlay stay independent of persisted UI trace preference.
  const mSse = setup();
  let sseDone!: () => void;
  const ssePromise = new Promise<void>(resolve => { sseDone = resolve; });
  const cSse = mountStudioCapture(mSse.bridge, {
    replyId: () => "r", prepare: async () => {}, evaluator: () => mSse.evaluator,
    captured: () => sseDone(), error: err => { throw err; },
  }, mSse.doc);
  const events = new EventTarget();
  cSse.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "sse1", issued_ms: Date.now(), hide_props: false }) }));
  await ssePromise;
  assert.equal(forms.at(-1)!.form.get("overlay"), null, "SSE command without overlay must not inherit UI trace selector");
  mSse.f.restored();
});

import { partitionTimelineRange } from './timeline-range.ts';
import { traceTileLabel } from './skeletal-trace-render.ts';
for (const frames of [1, 3, 9]) test('range composite PNG intervals N=' + frames, async () => {
  const { f, evaluator } = traced();
  const result = await captureSequence(f.input, { labels, hideProps: true, document: f.doc, evaluator,
    frames, startSec: .2, endSec: 2.8, view: 'front_side', overlay: 'skeletal_trace', maxFrames: 9 });
  assert.equal(result.blob.type, 'image/png');
  assert.deepEqual([result.width, result.height], frames === 9 ? [3072, 1488] : [1024, 48 + frames * 480]);
  const parts = partitionTimelineRange(.2, 2.8, frames, 3);
  parts.forEach((part, i) => { for (const view of ['Front', 'Side']) assert.ok(f.labels.includes(traceTileLabel(i, { start: part.startSec, end: part.endSec }, view))); });
  assert.equal(f.renders, frames * 2); f.restored();
});

for (const mode of ['off', 'full']) test('range honors toolbar trace bones: ' + mode, async t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { origin: 'https://studio.test' } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, 'location', previous); else Reflect.deleteProperty(globalThis, 'location'); });
  const m = captureMountFixture(new Map([[STUDIO_CAPTURE_TRACE_STORAGE_KEY, mode]]));
  const render = m.f.input.renderer.render.bind(m.f.input.renderer);
  m.f.input.renderer.render = (scene, camera) => { const prop = m.f.input.props[0]!; const old = prop.visible; prop.visible = false; try { render(scene, camera); } finally { prop.visible = old; } };
  t.mock.method(globalThis, 'fetch', async () => ({ ok: true, json: async () => ({ captured: true, filename: '0123456789abcdef-1.png' }) }));
  const controller = mountStudioCapture(m.bridge, { replyId: () => 'r', prepare: async () => {}, evaluator: () => m.evaluator, captured() {}, error: error => { throw error; } }, m.doc);
  assert.equal(await controller.range({ startSec: .2, endSec: 1.8, splits: 3, mention: '[range]' }), 'staged');
  assert.ok((m.boneCalls.get('leftHand') ?? 0) > 1);
  assert.equal((m.boneCalls.get('leftIndexProximal') ?? 0) > 1, mode === 'full');
  m.f.restored();
});
