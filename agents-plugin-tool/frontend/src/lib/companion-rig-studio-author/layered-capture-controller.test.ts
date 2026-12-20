import { test } from "node:test";
import assert from "node:assert/strict";
import { Element as DomElement, deferred, tick } from "./workspace-fixture.test.ts";
import { mountStudioSimulator } from "./sm-panel.ts";
import {
  CAPTURE_TEXT, LAYERED_CAPTURE_MAX_WAIT_MS, SMOKE_LAYERED_TIMES_SEC, createCaptureCommandGuard,
  layeredFailureNote, mountStudioCapture, showCapturePreview, uploadStudioCapture, uploadStudioLayeredFailure,
} from "./capture-controller.ts";
import type { StudioLayeredCaptureDeps } from "./capture-controller.ts";
import type { StudioBridge } from "./bridge.ts";
import type { CompanionStudioLayeredEvent } from "./layered-replay-events.ts";
import type { LayeredReplayResult } from "./layered-replay-capture.ts";
import type { SimSession } from "./sm-session.ts";
import type { StudioCaptureMetadata } from "./studio-context-chip.ts";
import type { StudioMixerDriver } from "./sm-stage-driver.ts";

class El extends EventTarget {
  tag: string; children: El[] = []; id = ""; className = ""; textContent = ""; type = ""; src = ""; href = ""; download = ""; alt = ""; width = 0; height = 0;
  hidden = false; disabled = false; removed = false; opened = false; dataset: Record<string, string> = {}; attributes = new Map<string, string>();
  parentNode: El | null = null;
  classList = { contains: (name: string) => this.className.split(/\s+/).includes(name), toggle: () => {} };
  constructor(tag: string) { super(); this.tag = tag; }
  append(...nodes: El[]) { for (const node of nodes) { node.parentNode = this; this.children.push(node); } }
  setAttribute(name: string, value: string) {
    this.attributes.set(name, value);
    if (name === "id") this.id = value;
    if (name === "class") this.className = value;
    if (name.startsWith("data-")) this.dataset[name.slice(5).replace(/-([a-z])/g, (_, c: string) => c.toUpperCase())] = value;
  }
  remove() { this.removed = true; if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this); }
  showModal() { this.opened = true; }
  close() { this.dispatchEvent(new Event("close")); }
  all(): El[] { return this.children.flatMap(child => [child, ...child.all()]); }
}

function makeDoc(chat = false) {
  const elements = new Map<string, El>();
  const body = new El("body");
  const posts: unknown[] = [];
  const frame = { hidden: false, src: "https://studio.test/chat", contentWindow: { postMessage: (message: unknown) => posts.push(message) },
    getAttribute: () => frame.src, contentDocument: { getElementById: () => chat ? {} : null } };
  const status = { dataset: { state: "running" } };
  const layeredButtons: El[] = [];
  const getById = (id: string) => {
    if (id === "studioChat") return chat ? frame : null;
    if (id === "studioAgentStatus") return status;
    if (id === "studioCapturePreview") return body.children.find(child => child.id === id) ?? null;
    return elements.get(id) ?? null;
  };
  const doc = Object.assign(new EventTarget(), {
    body,
    createElement: (tag: string) => new El(tag),
    getElementById: getById,
    querySelectorAll: (selector: string) => selector === '[data-sim-action="layered-capture"]' ? layeredButtons : [],
  }) as unknown as Document;
  return { doc, body, posts, layeredButtons, elements };
}

function withLocation(t: { after(fn: () => void): void }) {
  const previous = Object.getOwnPropertyDescriptor(globalThis, "location");
  Object.defineProperty(globalThis, "location", { configurable: true, value: { origin: "https://studio.test" } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, "location", previous); else Reflect.deleteProperty(globalThis, "location"); });
}

function withClipboard(t: { after(fn: () => void): void }, writes: string[]) {
  const previous = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { clipboard: { writeText: async (text: string) => { writes.push(text); } } } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, "navigator", previous); else Reflect.deleteProperty(globalThis, "navigator"); });
}

const EVENT: CompanionStudioLayeredEvent = { t_sec: 0, type: "layer", lane: "base", clip: "idle", action: "enter" };
const RESULT: LayeredReplayResult = {
  blob: new Blob(["png"], { type: "image/png" }), width: 1024, height: 528, hideProps: false, focusSource: "raycast",
  mode: "sequence", view: "front_side", frameCount: 4, frameTimesS: [0, 1.15, 2.3, 3.45],
  layered: true, layered_events: [EVENT], layered_events_truncated: false,
};

function bridge(input: unknown = {}) {
  return { state: { packInfo: { id: "pack" }, playTime: 0.5, selectedKey: "clip" }, getSelectedItem: () => null,
    stage: { getCaptureInputs: () => input } } as unknown as StudioBridge;
}

function layeredDeps(capture: StudioLayeredCaptureDeps["capture"], now: () => number = () => Date.now()): StudioLayeredCaptureDeps {
  return { session: {} as SimSession, mixerDriver: {} as StudioMixerDriver, capture, now };
}

const metadata = (extra: object = {}) => ({ captured: true, filename: "0123456789abcdef-1.png", attachment_url: "/a", ...extra });

test("layered guard mirrors Go validation, trims kinds, clamps deadlines and validates before dedup", () => {
  const now = 1_000_000;
  const raw = (extra: object = {}) => JSON.stringify({ capture_id: "lay_1", issued_ms: now, ...extra });
  const guard = createCaptureCommandGuard();
  const parsed = guard(raw({ layered: true, view: "front_side", times_sec: [0, 1, 2, 3], layered_preset: " smoke ",
    layered_events: undefined, deadline_unix_ms: now + 12_000 }), now);
  assert.deepEqual(parsed, { captureId: "lay_1", hideProps: false, view: "front_side", timesSec: [0, 1, 2, 3],
    layered: true, layeredPreset: "smoke", deadlineMs: now + 12_000 });
  // Max 30s elapsed budget: future deadlines clamp, absent deadlines default to 30s, past deadlines stay at 0 remaining.
  assert.equal((createCaptureCommandGuard()(raw({ capture_id: "lay_2", layered: true, times_sec: [0, 1], deadline_unix_ms: now + 90_000 }), now) as { deadlineMs: number }).deadlineMs, now + LAYERED_CAPTURE_MAX_WAIT_MS);
  assert.equal((createCaptureCommandGuard()(raw({ capture_id: "lay_3", layered: true, times_sec: [0, 1] }), now) as { deadlineMs: number }).deadlineMs, now + LAYERED_CAPTURE_MAX_WAIT_MS);
  assert.equal((createCaptureCommandGuard()(raw({ capture_id: "lay_4", layered: true, times_sec: [0, 1], deadline_unix_ms: now - 5 }), now) as { deadlineMs: number }).deadlineMs, now - 5);
  const trimmed = createCaptureCommandGuard()(raw({ capture_id: "lay_events", layered: true, view: "front_side", times_sec: [0, 2],
    layered_events: [{ at_sec: 1, kind: "  detonate  ", payload: { radius: 2 } }] }), now);
  assert.deepEqual((trimmed as { layeredEvents?: unknown }).layeredEvents, [{ at_sec: 1, kind: "detonate", payload: { radius: 2 } }]);
  // Layered freshness is 30s while solo stays at 15s.
  assert.ok(createCaptureCommandGuard()(raw({ capture_id: "fresh_30", layered: true, times_sec: [0, 1], issued_ms: now - 29_000 }), now));
  assert.equal(createCaptureCommandGuard()(raw({ capture_id: "stale_30", layered: true, times_sec: [0, 1], issued_ms: now - 30_001 }), now), undefined);
  assert.equal(createCaptureCommandGuard()(raw({ capture_id: "solo_stale", issued_ms: now - 15_001 }), now), undefined);

  const invalid = [
    { layered: true }, { layered: true, times_sec: [0] }, { layered: true, times_sec: [0, 1, 1, 1, 1, 1, 1] },
    { layered: true, view: "quad", times_sec: [0, 1, 2, 3, 4] }, { layered: true, times_sec: [0, 30.1] },
    { layered: true, times_sec: [1, 0] }, { layered: true, times_sec: [0, 1], frames: 2 },
    { layered: true, times_sec: [0, 1], start_sec: 0 }, { layered: true, times_sec: [0, 1], end_sec: 1 },
    { layered: true, times_sec: [0, 1], overlay: "skeletal_trace" }, { layered: true, times_sec: [0, 1], trace_steps: 12 },
    { layered: true, times_sec: [0, 1], trace_bones: "key" }, { layered: true, times_sec: [0, 1], layered_preset: "other" },
    { layered: true, times_sec: [0, 1], layered_preset: 1 }, { layered: true, times_sec: [0, 1], layered_duration_sec: 0.5 },
    { layered: true, times_sec: [0, 1], layered_duration_sec: 31 }, { layered: true, times_sec: [0, 1], layered_duration_sec: "2" },
    { layered: true, times_sec: [0, 1], layered_preset: "smoke", layered_events: [] },
    { layered: true, times_sec: [0, 1], layered_events: [{ at_sec: 0, kind: "x", zap: 1 }] },
    { layered: true, times_sec: [0, 1], layered_events: [{ at_sec: 0, kind: "   " }] },
    { layered: true, times_sec: [0, 1], layered_events: [{ at_sec: 0, kind: "é".repeat(65) }] },
    { layered: true, times_sec: [0, 1], layered_events: [{ at_sec: 1.5, kind: "x" }] },
    { layered: true, times_sec: [0, 1], layered_events: [{ at_sec: 0, kind: "x", payload: [] }] },
    { layered: true, times_sec: [0, 1], layered_events: Array.from({ length: 65 }, () => ({ at_sec: 0, kind: "x" })) },
    { layered: true, times_sec: [0, 1], layered_events: [{ at_sec: 0, kind: "x", payload: { blob: "x".repeat(65 * 1024) } }] },
    { layered: true, times_sec: [0, 1], deadline_unix_ms: "later" }, { layered: "yes", times_sec: [0, 1] },
    { layered_events: [] }, { layered_duration_sec: 2 }, { layered_preset: "smoke" }, { layered_preset: 1 },
  ];
  for (const extra of invalid) assert.equal(createCaptureCommandGuard()(raw(extra), now), undefined, JSON.stringify(extra));
  // 64 multi-byte runes pass; empty layered_preset trims to omitted; empty layered_events is a supplied list and rejects preset.
  assert.ok(createCaptureCommandGuard()(raw({ capture_id: "k64", layered: true, times_sec: [0, 1], layered_events: [{ at_sec: 0, kind: "é".repeat(64) }] }), now));
  assert.ok(createCaptureCommandGuard()(raw({ capture_id: "emptye", layered: true, times_sec: [0, 1], layered_events: [] }), now));
  assert.ok(createCaptureCommandGuard()(raw({ capture_id: "emptyp", layered: true, times_sec: [0, 1], layered_preset: "" }), now));
  // Validation happens before the dedupe claim: an invalid command never burns its capture_id.
  const claimGuard = createCaptureCommandGuard();
  assert.equal(claimGuard(raw({ capture_id: "claim", layered: true, times_sec: [0, 1], frames: 2 }), now), undefined);
  assert.ok(claimGuard(raw({ capture_id: "claim", layered: true, times_sec: [0, 1] }), now));
  assert.equal(claimGuard(raw({ capture_id: "claim", layered: true, times_sec: [0, 1], issued_ms: now }), now), undefined);
  // Per-entry dedupe retention: solo expires at 15s, layered at 30s; reused IDs are claimed again and then deduped.
  const ttl = createCaptureCommandGuard();
  assert.ok(ttl(raw({ capture_id: "solo_id", issued_ms: now }), now));
  assert.ok(ttl(raw({ capture_id: "solo_id", issued_ms: now + 16_000 }), now + 16_000));
  assert.equal(ttl(raw({ capture_id: "solo_id", issued_ms: now + 16_000 }), now + 16_000), undefined);
  assert.ok(ttl(raw({ capture_id: "lay_id", layered: true, times_sec: [0, 1], issued_ms: now }), now));
  assert.equal(ttl(raw({ capture_id: "lay_id", layered: true, times_sec: [0, 1], issued_ms: now + 20_000 }), now + 20_000), undefined);
  assert.ok(ttl(raw({ capture_id: "lay_id", layered: true, times_sec: [0, 1], issued_ms: now + 31_000 }), now + 31_000));
  assert.equal(ttl(raw({ capture_id: "lay_id", layered: true, times_sec: [0, 1], issued_ms: now + 31_000 }), now + 31_000), undefined);
});

test("layered upload sends multipart fields and omits the truncation flag unless true", async t => {
  const sent: FormData[] = [];
  t.mock.method(globalThis, "fetch", async (_url: unknown, init: RequestInit) => {
    sent.push(init.body as FormData); return { ok: true, json: async () => metadata({ layered: true }) };
  });
  const events: CompanionStudioLayeredEvent[] = [{ t_sec: 0, type: "layer", lane: "base", clip: "idle", action: "enter" }];
  await uploadStudioCapture({ ...RESULT, layered: true, layered_events: events, layered_events_truncated: false }, "p", "r", "cap");
  await uploadStudioCapture({ ...RESULT, layered: true, layered_events: events, layered_events_truncated: true }, "p", "r");
  assert.equal(sent[0]!.get("layered"), "1");
  assert.equal(sent[0]!.get("layered_events"), JSON.stringify(events));
  assert.equal(sent[0]!.get("layered_events_truncated"), null);
  assert.equal(sent[1]!.get("layered_events_truncated"), "1");
});

test("layered explicit failure posts no-PNG multipart with same binding/capture_id and bounded note", async t => {
  assert.equal(layeredFailureNote("  bad\u0000  worker\nstalled  "), "bad worker stalled");
  assert.ok(new TextEncoder().encode(layeredFailureNote("é".repeat(900))).length <= 1024);
  const requests: { url: string; init: RequestInit }[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    requests.push({ url, init });
    return { ok: true, json: async () => ({ captured: false, layered: true, capture_id: "cap", note: "unavailable" }) };
  });
  const result = await uploadStudioLayeredFailure("pack & id", "reply", "cap", "  state\u0000 machine\nnot ready  ");
  assert.equal(result.captured, false);
  const url = new URL(requests[0]!.url, "https://studio.test");
  assert.deepEqual(Object.fromEntries(url.searchParams), { pack_id: "pack & id", reply_id: "reply", capture_id: "cap" });
  const form = requests[0]!.init.body as FormData;
  assert.equal(form.get("pack_id"), "pack & id"); assert.equal(form.get("reply_id"), "reply"); assert.equal(form.get("capture_id"), "cap");
  assert.equal(form.get("layered"), "1"); assert.equal(form.get("layered_error"), "state machine not ready");
  assert.equal(form.get("image"), null); assert.equal(requests[0]!.init.method, "POST");
  assert.equal(requests[0]!.init.credentials, "same-origin");
  // Non-layered/claimed responses or HTTP errors reject; empty capture_id never posts.
  t.mock.restoreAll();
  t.mock.method(globalThis, "fetch", async () => ({ ok: true, json: async () => ({ captured: true, filename: "0123456789abcdef-1.png" }) }));
  await assert.rejects(uploadStudioLayeredFailure("p", "r", "cap", "x"));
  t.mock.restoreAll();
  t.mock.method(globalThis, "fetch", async () => ({ ok: false, status: 409 }));
  await assert.rejects(uploadStudioLayeredFailure("p", "r", "cap", "x"), { status: 409 });
  t.mock.restoreAll();
  await assert.rejects(uploadStudioLayeredFailure("p", "r", "", "x"));
});

test("layered preview renders expandable/copyable JSON, copy button and truncation notice", async t => {
  const writes: string[] = [];
  withClipboard(t, writes);
  const revoked: string[] = [];
  t.mock.method(URL, "createObjectURL", () => "blob:capture");
  t.mock.method(URL, "revokeObjectURL", (url: string) => revoked.push(url));
  const doc = makeDoc().doc;
  const preview = showCapturePreview({ ...RESULT, layered_events_truncated: true }, doc);
  const dialog = doc.body.children[0] as unknown as El;
  assert.equal(dialog.id, "studioCapturePreview");
  const all = dialog.all();
  assert.equal(all.find(node => node.tag === "h2")!.textContent, CAPTURE_TEXT.layered_preview);
  const details = all.find(node => node.tag === "details")!;
  assert.equal(details.className, "rsa-capture-layered-details");
  const summary = all.find(node => node.tag === "summary")!;
  assert.equal(summary.textContent, CAPTURE_TEXT.layered_events);
  assert.equal(all.find(node => node.tag === "img")!.alt, CAPTURE_TEXT.layered_preview);
  assert.equal(all.find(node => node.tag === "a")!.download, "studio-layered-front-side.png");
  const pre = all.find(node => node.tag === "pre")!;
  assert.equal(pre.textContent, JSON.stringify(RESULT.layered_events, null, 2));
  const copy = all.find(node => node.dataset.captureAction === "copy-layered-json")!;
  assert.equal(copy.textContent, CAPTURE_TEXT.layered_copy);
  copy.dispatchEvent(new Event("click"));
  assert.deepEqual(writes, [JSON.stringify(RESULT.layered_events, null, 2)]);
  assert.ok(all.some(node => node.dataset.captureTruncated === "true" && node.textContent === CAPTURE_TEXT.layered_truncated));
  preview.dispose(); assert.equal(dialog.removed, true); assert.deepEqual(revoked, ["blob:capture"]);
  const soloDoc = makeDoc().doc;
  showCapturePreview({ ...RESULT, layered: undefined, layered_events: undefined, layered_events_truncated: undefined }, soloDoc);
  const soloAll = (soloDoc.body.children[0] as unknown as El).all();
  assert.equal(soloAll.some(node => node.tag === "details" || node.tag === "pre"), false);
  assert.equal(soloAll.find(node => node.tag === "h2")!.textContent, CAPTURE_TEXT.preview);
});

test("manual layered capture with chat unavailable shows local front_side smoke preview", async t => {
  withLocation(t);
  withClipboard(t, []);
  t.mock.method(URL, "createObjectURL", () => "blob:layered");
  t.mock.method(URL, "revokeObjectURL", () => {});
  const { doc, body } = makeDoc(false);
  const calls: unknown[] = [];
  let errors = 0;
  const fetchMock = t.mock.method(globalThis, "fetch", async () => { throw new Error("should not upload"); });
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: async () => {}, captured: () => { throw new Error("no capture ack expected"); },
    error: () => { errors++; }, layered: layeredDeps(async (_S, session, driver, input, options, guard) => {
      calls.push({ session, driver, input, options, guard }); return { ...RESULT, layered_events_truncated: true };
    }),
  }, doc);
  await controller.layered();
  assert.equal(errors, 0); assert.equal(fetchMock.mock.callCount(), 0);
  assert.equal(calls.length, 1);
  const call = calls[0] as { options: Record<string, unknown>; guard: { deadlineMs: number; now: () => number; signal?: AbortSignal } };
  assert.equal(call.options.view, "front_side");
  assert.deepEqual(call.options.timesSec, [...SMOKE_LAYERED_TIMES_SEC]);
  assert.equal(call.options.layered, true); assert.equal(call.options.layered_preset, "smoke"); assert.equal(call.options.hideProps, false);
  assert.ok(call.guard.signal instanceof AbortSignal, "replay guard carries the shared deadline abort signal");
  assert.ok(call.guard.deadlineMs - call.guard.now() <= LAYERED_CAPTURE_MAX_WAIT_MS && call.guard.deadlineMs - call.guard.now() > LAYERED_CAPTURE_MAX_WAIT_MS - 1000);
  const dialog = body.children.find(child => child.id === "studioCapturePreview")!;
  const all = (dialog as unknown as El).all();
  assert.equal(all.find(node => node.tag === "h2")!.textContent, CAPTURE_TEXT.layered_preview);
  assert.match(all.find(node => node.tag === "pre")!.textContent, /"t_sec": 0/);
  assert.ok(all.some(node => node.dataset.captureTruncated === "true"));
});

test("manual layered capture with chat stages only on layered ack and falls back to preview when unacknowledged", async t => {
  withLocation(t);
  const { doc, body, posts } = makeDoc(true);
  const captured: StudioCaptureMetadata[] = [];
  const errors: unknown[] = [];
  let ack = true;
  const forms: FormData[] = [];
  t.mock.method(globalThis, "fetch", async (_url: unknown, init: RequestInit) => {
    forms.push(init.body as FormData);
    return { ok: true, json: async () => metadata(ack ? { layered: true } : {}) };
  });
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: async () => {}, captured: m => captured.push(m), error: e => errors.push(e),
    layered: layeredDeps(async () => RESULT),
  }, doc);
  await controller.layered();
  assert.equal(captured.length, 1); assert.equal(errors.length, 0);
  assert.equal(forms[0]!.get("layered"), "1");
  assert.equal(forms[0]!.get("layered_events"), JSON.stringify(RESULT.layered_events));
  assert.equal(forms[0]!.get("layered_events_truncated"), null);
  assert.equal(posts.length, 1);
  assert.deepEqual(posts[0], { wsCompanionCompact: "attach-ref", filename: "0123456789abcdef-1.png", url: "/a", views: undefined });
  assert.equal(body.children.some(child => child.id === "studioCapturePreview"), false);

  ack = false;
  await controller.layered();
  assert.equal(captured.length, 1, "unacknowledged upload must not be reported captured");
  assert.equal(posts.length, 1, "unacknowledged upload must not be staged in chat");
  assert.equal(errors.length, 1);
  assert.equal((errors[0] as Error).message, CAPTURE_TEXT.layered_unacknowledged);
  assert.ok(body.children.some(child => child.id === "studioCapturePreview"), "local preview fallback");
});

test("SSE layered command uploads with capture_id and succeeds only with layered metadata", async t => {
  withLocation(t);
  const { doc } = makeDoc(false);
  const requests: { url: string; init: RequestInit }[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    requests.push({ url, init }); return { ok: true, json: async () => metadata({ layered: true }) };
  });
  const calls: Record<string, unknown>[] = [];
  let resolveCaptured!: (value: StudioCaptureMetadata) => void;
  const captured = new Promise<StudioCaptureMetadata>(resolve => { resolveCaptured = resolve; });
  const errors: unknown[] = [];
  const clock = 1_700_000_000_000;
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: async () => {}, captured: value => resolveCaptured(value), error: e => errors.push(e),
    layered: layeredDeps(async (_S, _session, _driver, _input, options) => { calls.push(options as unknown as Record<string, unknown>); return { ...RESULT, layered_events_truncated: true }; }, () => clock),
  }, doc);
  const events = new EventTarget(); controller.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "sse_cap", issued_ms: clock, hide_props: true,
    layered: true, view: "front_side", times_sec: [0, 1], layered_preset: "smoke", deadline_unix_ms: clock + 15_000 }) }));
  const result = await captured;
  assert.equal(result.filename, "0123456789abcdef-1.png"); assert.equal(errors.length, 0);
  assert.equal(calls.length, 1); assert.equal(calls[0]!.layered_preset, "smoke"); assert.deepEqual(calls[0]!.timesSec, [0, 1]); assert.equal(calls[0]!.hideProps, true);
  const url = new URL(requests[0]!.url, "https://studio.test");
  assert.equal(url.searchParams.get("capture_id"), "sse_cap");
  const form = requests[0]!.init.body as FormData;
  assert.equal(form.get("layered"), "1"); assert.equal(form.get("layered_events"), JSON.stringify(RESULT.layered_events));
  assert.equal(form.get("layered_events_truncated"), "1");
});

test("SSE layered replay failure posts layered_error immediately and reports the original error", async t => {
  const { doc, body } = makeDoc(false);
  const requests: { url: string; init: RequestInit }[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    requests.push({ url, init });
    return { ok: true, json: async () => ({ captured: false, layered: true, capture_id: "fail_cap" }) };
  });
  let resolveError!: (value: unknown) => void;
  const error = new Promise<unknown>(resolve => { resolveError = resolve; });
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: async () => {}, captured: () => { throw new Error("must not capture"); }, error: resolveError,
    layered: layeredDeps(async () => { throw new Error("layered replay: state machine is not ready (still loading or unavailable)"); }),
  }, doc);
  const events = new EventTarget(); controller.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "fail_cap", issued_ms: Date.now(),
    layered: true, view: "front_side", times_sec: [0, 1], layered_preset: "smoke", deadline_unix_ms: Date.now() + 30_000 }) }));
  const err = await error;
  assert.match(String((err as Error).message), /state machine is not ready/);
  assert.equal(requests.length, 1);
  const url = new URL(requests[0]!.url, "https://studio.test");
  assert.deepEqual(Object.fromEntries(url.searchParams), { pack_id: "pack", reply_id: "reply", capture_id: "fail_cap" });
  const form = requests[0]!.init.body as FormData;
  assert.equal(form.get("layered"), "1");
  assert.equal(form.get("layered_error"), "layered replay: state machine is not ready (still loading or unavailable)");
  assert.equal(form.get("image"), null);
  assert.equal(body.children.some(child => child.id === "studioCapturePreview"), false);
});

test("deadline covers queued layered work and expired jobs neither replay nor post failure", async t => {
  withLocation(t);
  const { doc, layeredButtons } = makeDoc(false);
  const button = new El("button"); button.dataset.baseDisabled = "false"; layeredButtons.push(button);
  let clock = 2_000_000;
  const gate = deferred<void>();
  const calls: string[] = [];
  const forms: FormData[] = [];
  const errors: unknown[] = [];
  let resolveError!: (value: unknown) => void;
  const secondError = new Promise<unknown>(resolve => { resolveError = resolve; });
  let resolveCaptured!: (value: StudioCaptureMetadata) => void;
  const firstCaptured = new Promise<StudioCaptureMetadata>(resolve => { resolveCaptured = resolve; });
  t.mock.method(globalThis, "fetch", async (_url: unknown, init: RequestInit) => {
    forms.push(init.body as FormData); return { ok: true, json: async () => metadata({ layered: true }) };
  });
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: async () => {},
    captured: value => resolveCaptured(value), error: value => { errors.push(value); resolveError(value); },
    layered: layeredDeps(async (_S, _session, _driver, _input, options) => {
      calls.push(String(options.timesSec)); await gate.promise; return RESULT;
    }, () => clock),
  }, doc);
  const events = new EventTarget(); controller.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "first", issued_ms: clock, layered: true,
    view: "front_side", times_sec: [0, 1], layered_preset: "smoke", deadline_unix_ms: clock + 30_000 }) }));
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "second", issued_ms: clock, layered: true,
    view: "front_side", times_sec: [0, 2], layered_preset: "smoke", deadline_unix_ms: clock + 5_000 }) }));
  assert.equal(button.disabled, true, "shared serial queue busy state disables the Mode D button");
  // A remounted Mode D button is found dynamically by syncButtons.
  const remounted = new El("button"); remounted.dataset.baseDisabled = "false"; remounted.disabled = true;
  layeredButtons.splice(0, 1, remounted);
  clock += 6_000;
  gate.resolve();
  await firstCaptured;
  const err = await secondError;
  assert.match(String((err as Error).message), /deadline exceeded/);
  assert.equal(calls.length, 1, "the expired queued job never runs the replay");
  assert.equal(forms.length, 1, "expired job skips layered_error POST and first job uploads once");
  assert.equal(forms[0]!.get("capture_id"), "first");
  assert.equal(errors.length, 1);
  await tick();
  assert.equal(remounted.disabled, false, "queue release syncs the remounted button");
  assert.equal(controller.busy(), false);
});

test("deadline aborts upload POST+response and releases the queue without stale captured metadata", async t => {
  withLocation(t);
  const { doc, body } = makeDoc(false);
  const errors: unknown[] = [];
  let resolveError!: (value: unknown) => void;
  const errorDone = new Promise<unknown>(resolve => { resolveError = resolve; });
  let aborted = false;
  let uploads = 0;
  t.mock.method(globalThis, "fetch", (_url: unknown, init: RequestInit) => {
    uploads++;
    return new Promise((_resolve, reject) => {
      const signal = init.signal!;
      assert.ok(signal, "upload fetch receives an abort signal");
      signal.addEventListener("abort", () => { aborted = true; reject(new Error("aborted")); }, { once: true });
    });
  });
  const clock = 5_000_000;
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: async () => {}, captured: () => { throw new Error("must not capture"); }, error: value => { errors.push(value); resolveError(value); },
    layered: layeredDeps(async () => RESULT, () => clock),
  }, doc);
  const events = new EventTarget(); controller.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "slow_upload", issued_ms: clock, hide_props: false,
    layered: true, view: "front_side", times_sec: [0, 1], layered_preset: "smoke", deadline_unix_ms: clock + 25 }) }));
  const err = await errorDone;
  assert.match(String((err as Error).message), /deadline exceeded/);
  assert.equal(aborted, true, "fetch receives an abort signal tied to the deadline");
  assert.equal(uploads, 1, "no failure POST after deadline expiry");
  assert.equal(body.children.some(child => child.id === "studioCapturePreview"), false);
  assert.equal(errors.length, 1);
  await tick();
  assert.equal(controller.busy(), false);
});

test("deadline covers prepare wait and releases the queue", async t => {
  const { doc } = makeDoc(false);
  let captureCalls = 0;
  let resolveError!: (value: unknown) => void;
  const errorDone = new Promise<unknown>(resolve => { resolveError = resolve; });
  const clock = 6_000_000;
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: () => new Promise<void>(() => {}), captured: () => { throw new Error("must not capture"); }, error: resolveError,
    layered: layeredDeps(async () => { captureCalls++; return RESULT; }, () => clock),
  }, doc);
  const events = new EventTarget(); controller.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "slow_prepare", issued_ms: clock, hide_props: false,
    layered: true, view: "front_side", times_sec: [0, 1], layered_preset: "smoke", deadline_unix_ms: clock + 25 }) }));
  const err = await errorDone;
  assert.match(String((err as Error).message), /deadline exceeded/);
  assert.equal(captureCalls, 0);
  await tick();
  assert.equal(controller.busy(), false);
});

test("deadline aborts replay via guard signal and waits for restoration before the next queued job", async t => {
  withLocation(t);
  const { doc } = makeDoc(false);
  const order: string[] = [];
  const aborted = deferred<void>();
  const restore = deferred<void>();
  const errors: unknown[] = [];
  let resolveSecond!: (value: StudioCaptureMetadata) => void;
  const secondCaptured = new Promise<StudioCaptureMetadata>(resolve => { resolveSecond = resolve; });
  const forms: FormData[] = [];
  t.mock.method(globalThis, "fetch", async (_url: unknown, init: RequestInit) => {
    forms.push(init.body as FormData); return { ok: true, json: async () => metadata({ layered: true }) };
  });
  const clock = 7_000_000;
  let calls = 0;
  const controller = mountStudioCapture(bridge(), {
    replyId: () => "reply", prepare: async () => {}, captured: value => resolveSecond(value), error: value => errors.push(value),
    layered: layeredDeps(async (_S, _session, _driver, _input, _options, guard) => {
      const call = ++calls;
      if (call === 1) {
        const signal = (guard as { signal?: AbortSignal } | undefined)?.signal;
        if (!signal) throw new Error("missing replay guard signal");
        order.push("replay-start");
        await new Promise<void>((_resolve, reject) => {
          signal.addEventListener("abort", () => {
            order.push("abort");
            aborted.resolve();
            void restore.promise.then(() => { order.push("restored"); reject(new Error("replay aborted after restore")); });
          }, { once: true });
        });
      }
      order.push("second-start");
      return RESULT;
    }, () => clock),
  }, doc);
  const events = new EventTarget(); controller.listen(events as EventSource, () => true);
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "first_abort", issued_ms: clock,
    layered: true, view: "front_side", times_sec: [0, 1], layered_preset: "smoke", deadline_unix_ms: clock + 25 }) }));
  events.dispatchEvent(new MessageEvent("studio-capture", { data: JSON.stringify({ capture_id: "second_after", issued_ms: clock,
    layered: true, view: "front_side", times_sec: [0, 2], layered_preset: "smoke", deadline_unix_ms: clock + 5000 }) }));
  await aborted.promise;
  assert.deepEqual(order, ["replay-start", "abort"]);
  assert.equal(controller.busy(), true, "queue stays busy while replay restores");
  restore.resolve();
  const captured = await secondCaptured;
  assert.equal(captured.filename, "0123456789abcdef-1.png");
  assert.deepEqual(order, ["replay-start", "abort", "restored", "second-start"]);
  assert.equal(calls, 2);
  assert.equal(forms.length, 1, "expired replay posts no failure and only the next job uploads");
  assert.equal(forms[0]!.get("capture_id"), "second_after");
  assert.equal(errors.length, 1);
  assert.match(String((errors[0] as Error).message), /deadline exceeded/);
  await tick();
  assert.equal(controller.busy(), false);
});

test("sm-panel renders the Mode D layered button beside Run/Stop and wires click/busy state", async t => {
  const root = new DomElement("div"); root.id = "studioSim";
  const previous = Object.getOwnPropertyDescriptor(globalThis, "document");
  Object.defineProperty(globalThis, "document", { configurable: true, value: {
    getElementById: (id: string) => id === "studioSim" ? root : null,
    createElement: (tag: string) => new DomElement(tag),
  } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, "document", previous); else Reflect.deleteProperty(globalThis, "document"); });
  let clicks = 0, busy = false;
  const simulator = mountStudioSimulator({
    fetch: async () => new Response(null, { status: 204 }), createHost: () => { throw new Error("no host"); }, broadcast() {},
    now: () => 0, builtins: () => ({}), catalogOf: () => ({ clips: [], expressions: [], gestures: [] }),
    layeredCapture: () => { clicks++; }, layeredBusy: () => busy,
  });
  const pack = { id: "pack", rev: "r0", manifest: {}, editable: true };
  await simulator.session.pack(pack);
  const findButton = () => root.querySelectorAll('[data-sim-action="layered-capture"]')[0] as unknown as DomElement | undefined;
  const button = findButton();
  assert.ok(button, "layered capture button exists");
  assert.equal(button.disabled, false);
  button.listeners.get("click")!({});
  assert.equal(clicks, 1);
  busy = true;
  await simulator.session.pack(pack);
  assert.equal(findButton()!.disabled, true, "shared capture busy disables the button");
  busy = false;
  await simulator.session.pack(pack);
  assert.equal(findButton()!.disabled, false);
  simulator.stop();
});
