import assert from "node:assert/strict";
import test from "node:test";
import { boundedCaptureContext, boundedWindowCapture, captureJSON, returnedWindowCaptureSlots, windowCaptureBlock } from "./capture-serialization.ts";
import { validCaptureContext, validFrameContext } from "./capture-context.ts";
import { projectCaptureContext, validCaptureProjection, serializeCaptureDOM } from "./capture-projection.ts";
import type { CaptureContext } from "./window-capture-contract.ts";

const context = (): CaptureContext => ({ v: 1, source: "main", hits: [1],
  nodes: [{ id: 1, parent: null, segment: "button#save", text: "Save [Image #4] <ucmd>?", children: [] }],
  partial: false, truncated: false });
const capture = () => ({ card: "window", rect: { x: 1, y: 2, width: 30, height: 40 }, image: 9,
  raster: "ok", lineage: null, lineageState: "none", note: '  first\n[Image #9] [Text #1] <selection> <ucmd> \u2028\u2029\nlast  ', context: context() });

test("window wire is deterministic, readable and escapes every inbox scanner delimiter", () => {
  const c = capture(), wire = windowCaptureBlock(c);
  assert.equal(wire, windowCaptureBlock(structuredClone(c)));
  assert.match(wire, /^Window capture v1 \(30x40 at 1,2 css px\) \[Image #9\]\n/);
  assert.equal((wire.match(/\[Image #/g) || []).length, 1);
  assert(!wire.includes("[Text #") && !wire.includes("<") && !wire.includes("\u2028") && !wire.includes("\u2029"));
  assert(wire.includes("\\n") && wire.includes("\\u005bImage #9]"));
  const rows = returnedWindowCaptureSlots({ text: "ordinary\n" + wire + "\nafter", images: ["unrelated.png", "capture.png"], nums: [1, 9] });
  assert.equal(rows.length, 1);
  assert.deepEqual(rows[0]!.capture, c);
  assert.deepEqual(rows[0]!.imageSlots, [1]);
  assert.equal(rows[0]!.start, 9);
  assert.equal(rows[0]!.end, 9 + wire.length);
  assert.equal(rows[0]!.capture.note, c.note);
});

test("only canonical complete blocks with a unique image owned by this response rehydrate", () => {
  const wire = windowCaptureBlock(capture());
  for (const res of [
    { text: wire, images: [], nums: [] },
    { text: wire, images: ["other.png"], nums: [1] },
    { text: wire, images: ["a.png", "b.png"], nums: [9, 9] },
    { text: wire, images: [null], nums: [9] },
    { text: wire.replace('"v":1', '"v":2'), images: ["a.png"], nums: [9] },
    { text: wire.replace("Note (JSON): ", "Note (JSON):  "), images: ["a.png"], nums: [9] },
    { text: "prose " + wire, images: ["a.png"], nums: [9] },
    { text: wire.replace("\\u005b", "["), images: ["a.png"], nums: [9] },
    { text: wire.replace("End window capture v1", ""), images: ["a.png"], nums: [9] },
  ]) assert.deepEqual(returnedWindowCaptureSlots(res), [], JSON.stringify(res));
  assert.deepEqual(returnedWindowCaptureSlots({ text: "Preview capture: /a.html [Image #9]\nNote: original", images: ["a.png"], nums: [9] }), []);
});

test("removed raster retains the exact user note without needing Desktop capabilities", () => {
  const c = { ...capture(), image: null, raster: "image-removed", note: '\n[Text #1]\n<textref id="#1">literal</textref>\n' };
  const rows = returnedWindowCaptureSlots({ text: windowCaptureBlock(c) });
  assert.equal(rows.length, 1);
  assert.equal(rows[0]!.capture.note, c.note);
  assert.deepEqual(rows[0]!.imageSlots, []);
  assert.equal(rows[0]!.capture.image, null);
  assert.equal(rows[0]!.capture.raster, "image-removed");
});

test("untrusted context is validated without widening the preview-only reader", () => {
  assert(validCaptureContext(context()));
  assert.equal(validFrameContext(context()), null);
  assert(validFrameContext({ ...context(), source: "frame" }));
  for (const patch of [
    { hits: [2] }, { hits: [1, 1] }, { nodes: [{ ...context().nodes[0], parent: 1 }] },
    { source: "outside" }, { partial: "false" }, { extra: true }, { nodes: Array(521).fill(context().nodes[0]) },
  ]) {
    assert.equal(boundedWindowCapture({ ...capture(), context: { ...context(), ...patch } }), null);
  }
  for (const patch of [{ path: "/invented" }, { image: 0 }, { raster: "capture-failed" }, { note: "é".repeat(32769) },
    { rect: { x: 0, y: 0, width: 16385, height: 2 } }, { lineage: {} }, { lineageState: "invalid" }]) {
    assert.equal(boundedWindowCapture({ ...capture(), ...patch }), null);
  }
  assert.equal(boundedCaptureContext(context(), "frame"), null);
});

test("context escaping stays within 16 KiB by retaining whole paths with explicit truncation", () => {
  const raw: CaptureContext = { ...context(), hits: [], nodes: [] };
  for (let id = 1; id <= 40; id++) {
    raw.hits.push(id);
    raw.nodes.push({ id, parent: null, segment: "div.item", text: "<[".repeat(100), children: [] });
  }
  assert(validCaptureContext(raw));
  const out = boundedCaptureContext(raw, "main")!;
  assert(out.truncated);
  assert(out.hits.length < 40);
  assert(Buffer.byteLength(captureJSON(out)) <= 16384);
  assert(validCaptureContext(out));
});

test("multiple captures retain slot alignment with mixed-width numbers and unrelated marker prose", () => {
  const a = capture(), b = { ...capture(), image: 100, context: { ...context(), source: "secondary" } };
  const text = "[Image #1] [Text #1]\n" + windowCaptureBlock(a) + "\nordinary [Image #100]\n" + windowCaptureBlock(b);
  const rows = returnedWindowCaptureSlots({ text, images: ["a.png", "b.png", "ordinary.png"], nums: [9, 100, 1] });
  assert.deepEqual(rows.map(r => r.imageSlots), [[0], [1]]);
  assert.deepEqual(rows.map(r => text.slice(r.start, r.end)), [windowCaptureBlock(a), windowCaptureBlock(b)]);
});


test("stored window captures retain every lineage state without requiring camera context", () => {
  const { context: omitted, ...raw } = capture();
  for (const lineageState of ["none", "ok", "empty", "timeout", "unavailable"]) {
    const result = boundedWindowCapture({ ...raw, lineageState });
    assert(result);
    assert.equal(result.lineageState, lineageState);
    assert(!Object.hasOwn(result, "context"));
  }
  for (const lineageState of [null, 1, true, { toString: () => "ok" }])
    assert.equal(boundedWindowCapture({ ...raw, lineageState }), null);
  assert.equal(boundedWindowCapture({ ...raw, context: null }), null);
  // Legacy blocks need context; reconstructed canonical captures do not use this codec.
  assert.equal(windowCaptureBlock(raw), "");
});

test("stored projections are copied, validated and re-fitted while lineage state survives restore", () => {
  const projection = projectCaptureContext(context())!;
  const over = { ...projection, context: Array(6).fill("&".repeat(120)) };
  const c = boundedWindowCapture({ ...capture(), lineageState: "timeout", projection: over })!;
  assert(c.projection);
  assert.deepEqual(c.projection, validCaptureProjection(over));
  assert(c.projection.budgetTruncated);
  assert.equal(c.lineageState, "timeout");
  assert(Buffer.byteLength(serializeCaptureDOM(c.projection)) <= 2048);
  assert.deepEqual(boundedWindowCapture(c), c);
  c.projection.items[0]!.text = "Changed";
  assert.notEqual(over.items[0]!.text, "Changed");
  for (const bad of [{}, { ...projection, v: 2 }, { ...projection, context: [], ancestorsTruncated: true },
    { ...projection, items: [{ selector: "bad selector", text: "" }] }])
    assert.equal(boundedWindowCapture({ ...capture(), projection: bad }), null);
  assert.equal(boundedWindowCapture({ ...capture(), projection: null })!.projection, null);
});

test("classic WsCaptureSerialization entry carries the codec plus the projection pair like preview-region-capture", async () => {
  const g = globalThis as { window?: unknown };
  const prev = g.window;
  const win: Record<string, unknown> = {};
  g.window = win;
  try {
    await import("../capture-serialization.ts");
    const bound = win.WsCaptureSerialization as Record<string, unknown>;
    assert.ok(bound);
    for (const name of ["boundedCaptureContext", "boundedWindowCapture", "captureJSON", "windowCaptureBlock", "returnedWindowCaptureSlots"]) {
      assert.equal(typeof bound[name], "function", name);
    }
    const rebound = await import("../preview-region-capture.ts");
    assert.equal(bound.projectCaptureContext, rebound.projectCaptureContext);
    assert.equal(bound.captureLineageState, rebound.captureLineageState);
    assert.equal(bound.windowCaptureBlock, windowCaptureBlock);
  } finally {
    if (prev === undefined) delete g.window; else g.window = prev;
  }
});
