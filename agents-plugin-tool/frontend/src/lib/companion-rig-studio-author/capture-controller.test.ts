import { studioBackdrop, resolveBackdrop } from "./backdrop.ts";
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { CAPTURE_TEXT, mountStudioCapture, createCaptureCommandGuard, uploadStudioCapture, studioChatAvailable, showCapturePreview } from './capture-controller.ts';
import type { StudioCaptureMetadata } from './studio-context-chip.ts';
import { STUDIO_PREVIEW_MAX_AGE_MS } from './preview.ts';
const result = { blob: new Blob(['raw PNG'], { type: 'image/png' }), width: 1024, height: 1024, hideProps: true, focusSource: 'raycast' as const };
test('guard validates freshness, malformed commands, defaults and capture ID dedupe before async work', () => {
  const guard = createCaptureCommandGuard(), now = 1000000;
  const raw = (extra: object = {}) => JSON.stringify({ capture_id: 'valid_1', issued_ms: now, ...extra });
  for (const invalid of ['{', 'null', '[]', raw({ capture_id: '' }), raw({ capture_id: 'a/b' }), raw({ capture_id: 'a'.repeat(65) }), raw({ issued_ms: '1' }), raw({ hide_props: 'true' }), raw({ issued_ms: now - STUDIO_PREVIEW_MAX_AGE_MS - 1 }), raw({ issued_ms: now + STUDIO_PREVIEW_MAX_AGE_MS + 1 })]) assert.equal(guard(invalid, now), undefined);
  assert.deepEqual(guard(raw(), now), { captureId: 'valid_1', hideProps: false });
  assert.equal(guard(raw({ hide_props: true }), now), undefined);
  assert.deepEqual(guard(raw({ capture_id: 'second', hide_props: true }), now), { captureId: 'second', hideProps: true });
  assert.ok(guard(raw({ issued_ms: now + STUDIO_PREVIEW_MAX_AGE_MS + 1 }), now + STUDIO_PREVIEW_MAX_AGE_MS + 1));
});
test('upload sends multipart PNG metadata contract and manual upload omits capture_id', async t => {
  const metadata = { captured: true, filename: '0123456789abcdef-1.png', attachment_url: '/attachment' };
  const requests: { url: string; init: RequestInit }[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => { requests.push({ url, init }); return { ok: true, json: async () => metadata }; });
  assert.deepEqual(await uploadStudioCapture(result, 'pack & id', 'id:reply', 'capture_1'), metadata);
  await uploadStudioCapture(result, 'pack & id', 'id:reply');
  for (const [index, request] of requests.entries()) {
    const url = new URL(request.url, 'https://studio.test');
    assert.equal(url.pathname, '/api/companion/studio/capture');
    assert.deepEqual(Object.fromEntries(url.searchParams), { pack_id: 'pack & id', reply_id: 'id:reply', hide_props: 'true', focus_source: 'raycast', ...(index === 0 ? { capture_id: 'capture_1' } : {}) });
    assert.equal(request.init.method, "POST"); assert.equal(request.init.credentials, "same-origin");
    const form = request.init.body as FormData;
    assert.equal(await (form.get("image") as Blob).text(), await result.blob.text());
    assert.equal(form.get("mode"), "single"); assert.equal(form.get("view"), "quad");
    assert.equal(form.get("frame_count"), "1"); assert.equal(form.get("frame_times_s"), "[]");
  }
});
test('upload rejects HTTP failures and malformed server metadata', async t => {
  t.mock.method(globalThis, 'fetch', async () => ({ ok: false, status: 409 }));
  await assert.rejects(uploadStudioCapture(result, 'p', 'r'), { status: 409 });
  t.mock.restoreAll();
  t.mock.method(globalThis, 'fetch', async () => ({ ok: true, json: async () => ({ captured: true, filename: '../bad.png' }) }));
  await assert.rejects(uploadStudioCapture(result, 'p', 'r'));
});
class Element extends EventTarget {
  tag: string; children: Element[] = []; id = ''; className = ''; textContent = ''; type = ''; src = ''; href = ''; download = ''; alt = ''; width = 0; height = 0; removed = false; opened = false;
  constructor(tag: string) { super(); this.tag = tag; }
  append(...elements: Element[]) { this.children.push(...elements); }
  setAttribute() {}
  showModal() { this.opened = true; }
  close() { this.dispatchEvent(new Event('close')); }
  remove() { this.removed = true; }
}
test('preview opens dialog with PNG download and revokes its URL once on close, cancel or dispose', t => {
  const revoked: string[] = [];
  t.mock.method(URL, 'createObjectURL', (blob: Blob) => { assert.equal(blob, result.blob); return 'blob:capture'; });
  t.mock.method(URL, 'revokeObjectURL', (url: string) => revoked.push(url));
  for (const action of ['close', 'cancel', 'dispose']) {
    const body = new Element('body');
    const doc = { body, createElement: (tag: string) => new Element(tag) } as unknown as Document;
    const preview = showCapturePreview({ ...result, hideProps: action !== 'dispose' }, doc);
    const dialog = body.children[0]!;
    assert.equal(dialog.opened, true);
    const image = dialog.children.find(child => child.tag === 'img')!;
    const link = dialog.children.find(child => child.tag === 'a')!;
    assert.equal(image.src, 'blob:capture'); assert.equal(image.width, 1024);
    assert.equal(link.href, image.src); assert.equal(link.download, action === 'dispose' ? 'studio-4-view.png' : 'studio-4-view-no-props.png');
    if (action === 'close') dialog.children[0]!.children[1]!.dispatchEvent(new Event('click'));
    else if (action === 'cancel') dialog.dispatchEvent(new Event('cancel'));
    else preview.dispose();
    preview.dispose(); assert.equal(dialog.removed, true);
  }
  assert.deepEqual(revoked, ['blob:capture', 'blob:capture', 'blob:capture']);
});
test('chat requires same-origin frame, composer, reply and expanded UI, but accepts stopped chat', t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { origin: 'https://studio.test' } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, 'location', previous); else Reflect.deleteProperty(globalThis, 'location'); });
  let status = 'running', collapsed = false, composer = true;
  const frame = { hidden: false, src: 'https://studio.test/chat', contentWindow: {}, getAttribute: () => frame.src, contentDocument: { getElementById: () => composer ? {} : null } };
  const doc = { getElementById: (id: string) => id === 'studioChat' ? frame : id === 'studioAgentStatus' ? { dataset: { state: status } } : { classList: { contains: () => collapsed } } } as unknown as Document;
  assert.equal(studioChatAvailable(doc, 'reply'), frame);
  assert.equal(studioChatAvailable(doc, ''), undefined);
  for (const state of ['connecting', 'fork', 'closed', 'handed-off']) { status = state; assert.equal(studioChatAvailable(doc, 'reply'), undefined); }
  status = 'stopped'; assert.equal(studioChatAvailable(doc, 'reply'), frame);
  status = 'running'; collapsed = true; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
  collapsed = false; composer = false; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
  composer = true; frame.hidden = true; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
  frame.hidden = false; frame.src = 'https://other.test/chat'; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
});

test('stopped chat receives manual capture attach-ref without preview fallback', async t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { origin: 'https://studio.test' } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, 'location', previous); else Reflect.deleteProperty(globalThis, 'location'); });
  const f = captureFixture();
  const live = Object.assign(f.input.camera.clone(), { top: 2, bottom: -2, left: -3, right: 3, zoom: 2 });
  f.input.quadCameras = { perspective: live, front: live, right: live, top: live };
  const render = f.input.renderer.render;
  f.input.renderer.render = (scene, camera) => {
    assert.deepEqual(camera.position, live.position); assert.equal(camera.zoom, 2);
    render(scene, camera);
  };
  const posts: unknown[] = [];
  const frame = { hidden: false, src: 'https://studio.test/chat', contentWindow: { postMessage: (message: unknown) => posts.push(message) },
    getAttribute: () => frame.src, contentDocument: { getElementById: () => ({}) } };
  const status = { dataset: { state: 'stopped' } };
  const doc = Object.assign(new EventTarget(), f.doc, { getElementById: (id: string) => id === 'studioChat' ? frame : id === 'studioAgentStatus' ? status : null }) as unknown as Document;
  t.mock.method(globalThis, 'fetch', async () => ({ ok: true, json: async () => ({ captured: true, filename: '0123456789abcdef-1.png', attachment_url: '/attachment' }) }));
  const bridge = { state: { packInfo: { id: 'p' }, playTime: .5 }, getSelectedItem: () => null,
    stage: { getCaptureInputs: () => f.input } } as unknown as StudioBridge;
  let captured!: StudioCaptureMetadata;
  const controller = mountStudioCapture(bridge, { replyId: () => 'r', prepare: async () => {},
    captured: metadata => { captured = metadata; }, error: error => { throw error; } }, doc);
  await controller.manual(true);
  assert.equal(captured.filename, '0123456789abcdef-1.png');
  assert.deepEqual(posts, [{ wsCompanionCompact: 'attach-ref', filename: captured.filename, url: '/attachment',
    views: [CAPTURE_TEXT.current, CAPTURE_TEXT.front, CAPTURE_TEXT.side, CAPTURE_TEXT.top] }]);
  assert.equal((doc as unknown as { getElementById(id: string): Element | null }).getElementById('studioCapturePreview'), null);
  assert.equal(f.raycasts, 0); f.restored();
});

test("sequence guard validates optional fields and view caps before claiming IDs", () => {
  const now = 1000;
  const raw = (extra: object) => JSON.stringify({ capture_id: "seq", issued_ms: now, ...extra });
  for (const extra of [{ frames: 1 }, { frames: 2.5 }, { frames: 7 }, { frames: 5, view: "quad" }, { frames: 2, times_sec: [0, 1] }, { times_sec: [0] }, { times_sec: [0, 601] }, { start_sec: 0 }, { frames: 2, start_sec: 1, end_sec: 1 }, { view: "bad" }]) {
    const guard = createCaptureCommandGuard();
    assert.equal(guard(raw(extra), now), undefined); assert.ok(guard(raw({ frames: 2 }), now));
  }
  assert.deepEqual(createCaptureCommandGuard()(raw({ times_sec: [2, 0], view: "top" }), now), { captureId: "seq", hideProps: false, timesSec: [2, 0], view: "top" });
});
test("trace guard degrades bad overlay values instead of dropping the capture", () => {
  const now = 1000;
  const parse = (extra: object) => createCaptureCommandGuard()(JSON.stringify({ capture_id: "trace", issued_ms: now, ...extra }), now);
  const base = { captureId: "trace", hideProps: false };
  assert.deepEqual(parse({ overlay: "skeletal_trace", trace_steps: 24, trace_bones: "full" }), { ...base, overlay: "skeletal_trace", traceSteps: 24, traceBones: "full" });
  assert.deepEqual(parse({ overlay: "skeletal_trace" }), { ...base, overlay: "skeletal_trace", traceSteps: 12, traceBones: "key" });
  for (const bad of [{ trace_steps: 3 }, { trace_steps: 25 }, { trace_steps: 6.5 }, { trace_steps: "8" }, { trace_bones: "all" }])
    assert.deepEqual(parse({ overlay: "skeletal_trace", frames: 2, ...bad }), { ...base, overlay: "skeletal_trace", traceSteps: 12, traceBones: "key", frames: 2 });
  for (const ignored of [{ overlay: "motion_blur" }, { overlay: "none", trace_steps: 8 }, { trace_steps: 8, trace_bones: "full" }])
    assert.deepEqual(parse(ignored), base, JSON.stringify(ignored));
});
test("upload sends the overlay field only for a rendered trace", async t => {
  const sent: FormData[] = [];
  t.mock.method(globalThis, "fetch", async (_url: unknown, init: RequestInit) => {
    sent.push(init.body as FormData); return { ok: true, json: async () => ({ captured: true, filename: "0123456789abcdef-1.png" }) };
  });
  await uploadStudioCapture({ ...result, mode: "sequence", overlay: "skeletal_trace" }, "p", "r");
  await uploadStudioCapture({ ...result, note: "skeletal_trace skipped: humanoid unavailable" }, "p", "r");
  assert.equal(sent[0]!.get("overlay"), "skeletal_trace"); assert.equal(sent[0]!.get("mode"), "sequence");
  assert.equal(sent[1]!.get("overlay"), null); assert.equal(sent[1]!.get("note"), "skeletal_trace skipped: humanoid unavailable");
});
test("multipart includes actual sequence or fallback metadata", async t => {
  const sent: FormData[] = [];
  t.mock.method(globalThis, "fetch", async (_url: unknown, init: RequestInit) => {
    sent.push(init.body as FormData); return { ok: true, json: async () => ({ captured: true, filename: "0123456789abcdef-1.png" }) };
  });
  await uploadStudioCapture({ ...result, mode: "sequence", view: "front_side", frameCount: 3, frameTimesS: [0, 1, 2], note: "clamped" }, "p", "r");
  assert.deepEqual(["mode", "view", "frame_count", "frame_times_s", "note"].map(key => sent[0]!.get(key)), ["sequence", "front_side", "3", "[0,1,2]", "clamped"]);
});

import { captureFixture, traceHumanoid } from "./capture-fixture.test.ts";
import type { StudioBridge } from "./bridge.ts";
for (const request of [{}, { view: "front" }, { frames: 2 }, { frames: 2, view: "quad" }, { frames: 2, overlay: "skeletal_trace", trace_steps: 4 }]) test("SSE routes actual capture and upload: " + JSON.stringify(request), async t => {
  const f = captureFixture(), trace = "overlay" in request;
  if (trace) f.input.humanoid = traceHumanoid(["hips", "spine", "head"], name => [0, name.length * .05, 0]);
  let resolve!: () => void, reject!: (error: unknown) => void;
  const promise = new Promise<void>((ok, fail) => { resolve = ok; reject = fail; });
  const forms: FormData[] = [], sampled: number[] = [];
  t.mock.method(globalThis, "fetch", async (_url: unknown, init: RequestInit) => {
    forms.push(init.body as FormData); return { ok: true, json: async () => ({ captured: true, filename: "0123456789abcdef-1.png" }) };
  });
  const doc = Object.assign(new EventTarget(), f.doc, { getElementById: () => null }) as unknown as Document;
  const backdrop = studioBackdrop(doc); backdrop.cycle();
  const bridge = { state: { packInfo: { id: "p" }, playTime: .5 }, getSelectedItem: () => null,
    stage: { getCaptureInputs: () => f.input } } as unknown as StudioBridge;
  const controller = mountStudioCapture(bridge, { replyId: () => "r", prepare: async () => {},
    captured: () => resolve(), error: error => reject(error),
    evaluator: () => ({ durationSec: 2, begin: () => () => {}, evaluate: time => { sampled.push(time); } }),
  }, doc);
  const events = new EventTarget(); controller.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "route", issued_ms: Date.now(), hide_props: true, ...request }) }));
  await promise;
  const multi = "frames" in request, view = "view" in request ? request.view : multi ? "front_side" : "quad";
  assert.equal(forms[0]!.get("mode"), multi ? "sequence" : "single");
  assert.equal(forms[0]!.get("view"), view); assert.equal(forms[0]!.get("frame_count"), multi ? "2" : "1");
  assert.deepEqual(sampled, trace ? [1, 0, .25, .5, .75, 1, 1, 1.25, 1.5, 1.75, 2] : multi ? [0, 2] : []);
  assert.equal(forms[0]!.get("overlay"), trace ? "skeletal_trace" : null);
  assert.deepEqual(f.gradients[0], resolveBackdrop("mid-gray").stops, "SSE capture uses active Studio backdrop without wire arguments");
  f.restored();
});

test("Marking passes live quad snapshots into the transparent foreground capture", async () => {
  const f = captureFixture(), button = new EventTarget();
  const live = Object.assign(f.input.camera.clone(), { top: 3, bottom: -1, left: -3, right: 5, zoom: 1.8 });
  f.input.quadCameras = { perspective: live, front: live, right: live, top: live };
  let renders = 0;
  f.input.renderer.render = (_scene, camera) => {
    renders++; assert.deepEqual(camera.position, live.position); assert.equal(camera.zoom, 1.8);
    if (renders > 1) { assert.equal(camera.top, 3); assert.equal(camera.bottom, -1); }
    assert.equal(f.input.helpers[0]!.visible, false);
  };
  const boundary = new Error("foreground handed to markup");
  let complete!: (error: unknown) => void;
  const done = new Promise<unknown>(resolve => { complete = resolve; });
  const doc = Object.assign(new EventTarget(), f.doc, {
    getElementById: (id: string) => id === "btnStudioMarkup" ? button : id === "vp" ? { style: {}, dataset: {} } : null,
    createElement(tag: string) {
      // Stop at the editor DOM boundary after the real foreground capture completes.
      if (tag !== "canvas") throw boundary;
      return f.doc.createElement(tag);
    },
  }) as unknown as Document;
  const bridge = { state: { packInfo: { id: "p" }, playTime: .5 }, getSelectedItem: () => null,
    stage: { getCaptureInputs: () => f.input } } as unknown as StudioBridge;
  mountStudioCapture(bridge, { replyId: () => "r", prepare: async () => {},
    captured() {}, error: complete }, doc);
  button.dispatchEvent(new Event("click"));
  assert.equal(await done, boundary);
  assert.equal(renders, 4); assert.equal(f.raycasts, 0); f.restored();
});

for (const scenario of ['staged', 'rejected', 'offline', 'upload-failed', 'cancelled', 'failed', 'manual-busy']) test('range capture: ' + scenario, async t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { origin: 'https://studio.test' } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, 'location', previous); else Reflect.deleteProperty(globalThis, 'location'); });
  const writes: string[] = [];
  const nav = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { clipboard: { writeText: async (text: string) => { writes.push(text); } } } });
  t.after(() => { if (nav) Object.defineProperty(globalThis, 'navigator', nav); else Reflect.deleteProperty(globalThis, 'navigator'); });
  const f = captureFixture(), posts: unknown[] = [], forms: FormData[] = [], errors: unknown[] = [];
  f.input.humanoid = traceHumanoid(['hips', 'head'], () => [0, 0, 0]);
  const render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { const prop = f.input.props[0]!; const before = prop.visible; prop.visible = false; try { render(scene, camera); } finally { prop.visible = before; } };
  const frame = { hidden: scenario === 'offline', src: 'https://studio.test/chat', getAttribute: () => 'chat', contentDocument: { getElementById: () => ({}) }, contentWindow: { postMessage: (msg: unknown, _origin: string, ports?: MessagePort[]) => {
    posts.push(msg); ports?.[0]?.postMessage(scenario !== 'rejected');
  } } };
  const body = new Element('body');
  const doc = Object.assign(new EventTarget(), f.doc, { body,
    createElement: (tag: string) => tag === 'canvas' ? f.doc.createElement('canvas') : new Element(tag),
    getElementById: (id: string) => id === 'studioChat' ? frame : null }) as unknown as Document;
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  const bridge = { state: { packInfo: { id: 'p' }, playTime: .5 }, getSelectedItem: () => null, stage: { getCaptureInputs: () => f.input } } as unknown as StudioBridge;
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.ok(url.startsWith('/api/companion/studio/capture?')); forms.push(init.body as FormData);
    return { ok: scenario !== 'upload-failed', status: 500, json: async () => ({ captured: true, filename: '0123456789abcdef-1.png', attachment_url: '/att' }) };
  });
  const controller = mountStudioCapture(bridge, { replyId: () => 'r', prepare: async () => { await gate; if (scenario === 'failed') throw new Error('prepare failed'); },
    evaluator: () => ({ durationSec: 3, begin: () => () => {}, evaluate() {} }), captured() {}, error: error => errors.push(error) }, doc);
  const request = { splits: 9, startSec: 1, endSec: 2, mention: '[range]' };
  for (const bad of [{ splits: 0 }, { splits: 10 }, { splits: 1.5 }, { startSec: NaN }, { endSec: Infinity }, { endSec: 1 }]) assert.equal(controller.range({ ...request, ...bad }), undefined);
  const pending = scenario === 'manual-busy' ? controller.manual() : controller.range(request);
  assert.equal(controller.busy(), true); assert.equal(controller.range(request), undefined);
  if (scenario === 'cancelled') bridge.state.packInfo!.id = 'changed';
  release();
  const outcome = await pending;
  assert.equal(controller.busy(), false);
  if (scenario === 'manual-busy') { assert.equal(forms.length, 1); return; }
  assert.equal(outcome, scenario === 'offline' || scenario === 'upload-failed' || scenario === 'rejected' ? 'preview' : scenario);
  assert.equal(forms.length, ['offline', 'cancelled', 'failed'].includes(scenario) ? 0 : 1);
  if (scenario === 'staged') {
    assert.deepEqual(posts, [{ wsCompanionCompact: 'attach-ref', filename: '0123456789abcdef-1.png', url: '/att', views: undefined }, { wsCompanionCompact: 'studio-insert-text', text: request.mention, focus: false }]);
    assert.deepEqual(['frame_count', 'view', 'overlay'].map(k => forms[0]!.get(k)), ['9', 'front_side', 'skeletal_trace']);
  } else if (scenario === 'rejected') assert.deepEqual(posts, [{ wsCompanionCompact: 'attach-ref', filename: '0123456789abcdef-1.png', url: '/att', views: undefined }]);
  else assert.deepEqual(posts, []);
  assert.equal(errors.length, ['upload-failed', 'failed'].includes(scenario) ? 1 : 0);
  assert.deepEqual(writes, outcome === 'preview' ? [request.mention] : []);
  assert.equal(body.children.length, outcome === 'preview' ? 1 : 0);
});

test('range capture cancels when the selected clip changes while preparing', async t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { origin: 'https://studio.test' } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, 'location', previous); else Reflect.deleteProperty(globalThis, 'location'); });
  const writes: string[] = [], posts: unknown[] = [], forms: FormData[] = [], errors: unknown[] = [];
  const nav = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { clipboard: { writeText: async (text: string) => { writes.push(text); } } } });
  t.after(() => { if (nav) Object.defineProperty(globalThis, 'navigator', nav); else Reflect.deleteProperty(globalThis, 'navigator'); });
  const f = captureFixture();
  f.input.humanoid = traceHumanoid(['hips', 'head'], () => [0, 0, 0]);
  const body = new Element('body');
  const frame = { hidden: false, src: 'https://studio.test/chat', getAttribute: () => 'chat', contentDocument: { getElementById: () => ({}) }, contentWindow: { postMessage: (msg: unknown) => posts.push(msg) } };
  const doc = Object.assign(new EventTarget(), f.doc, {
    body,
    createElement: (tag: string) => tag === 'canvas' ? f.doc.createElement('canvas') : new Element(tag),
    getElementById: (id: string) => id === 'studioChat' ? frame : null,
  }) as unknown as Document;
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  const state = { packInfo: { id: 'p' }, selectedKey: 'clip-a', playTime: .5 };
  const bridge = { state, getSelectedItem: () => ({ clip: { key: state.selectedKey } }), stage: { getCaptureInputs: () => f.input } } as unknown as StudioBridge;
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    forms.push(init.body as FormData);
    return { ok: true, json: async () => ({ captured: true, filename: '0123456789abcdef-1.png', attachment_url: '/att' }) };
  });
  const controller = mountStudioCapture(bridge, { replyId: () => 'r', prepare: async () => { await gate; },
    evaluator: () => ({ durationSec: 3, begin: () => () => {}, evaluate() {} }), captured() {}, error: error => errors.push(error) }, doc);

  const pending = controller.range({ splits: 9, startSec: 1, endSec: 2, mention: '[range]' });
  assert.ok(pending);
  state.selectedKey = 'clip-b';
  release();

  assert.equal(await pending, 'cancelled');
  assert.deepEqual(forms, []);
  assert.deepEqual(posts, []);
  assert.deepEqual(writes, []);
  assert.deepEqual(errors, []);
  assert.equal(body.children.length, 0);
  f.restored();
});
