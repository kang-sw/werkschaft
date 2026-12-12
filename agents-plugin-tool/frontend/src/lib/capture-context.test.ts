import assert from "node:assert/strict";
import test from "node:test";
import {
  collectFrozenDOM, parseLineageResponse, regionContext, validFrameContext, validFrozen, validSnapshot,
} from "../preview-region-capture.ts";
import type { FrozenDOM, FrozenNode } from "./window-capture-contract.ts";

const viewport = { width: 600, height: 360 };
const rect = { x: 10, y: 20, width: 90, height: 40 };
const outside = { ...rect, x: 100 };
function item(id: number, parent: number | null = null): FrozenNode {
  return { id, parent, rank: id, segment: "div.item", rect };
}
function snapshot(...nodes: FrozenNode[]): FrozenDOM {
  return { nodes, viewport, partial: false, truncated: false };
}

test("centre by frozen paint rank, shared paths and direct fully selected text only", () => {
  const dom = snapshot(
    { ...item(1), rect: outside, text: "ancestor", textRect: outside },
    { ...item(2, 1), text: "clipped", textRect: rect },
    { ...item(3, 1), rank: 44, text: "front", textRect: { ...rect, width: 45 } },
    item(4, 1), { ...item(5), rect: outside },
  );
  const ctx = regionContext(dom, { ...rect, width: 89.75 }, "frame");
  assert.deepEqual(ctx.hits, [3, 2, 4]);
  assert.equal(ctx.nodes.length, 4);
  assert.deepEqual(ctx.nodes[0]?.children, [3, 2, 4]);
  assert.deepEqual(ctx.nodes.flatMap(n => n.text ? [n.text] : []), ["front"]);
  assert.equal(ctx.truncated, false);
  assert.deepEqual(validFrameContext(ctx), ctx);
  assert.deepEqual(regionContext(null, rect, "main"), {
    v: 1, source: "main", nodes: [], hits: [], partial: true, truncated: false,
  });
});

test("centre after hit cap, eight linked children, nearest twelve ancestors, UTF-8 budget", () => {
  const many = snapshot(item(1), ...Array.from({ length: 90 }, (_, i) => item(i + 2, 1)));
  const wide = regionContext(many, rect, "frame");
  assert.deepEqual(wide.hits, [91, ...Array.from({ length: 39 }, (_, i) => i + 1)]);
  assert.equal(wide.nodes[0]?.children.length, 8);
  assert(wide.truncated && validFrameContext(wide));
  const deep = snapshot(...Array.from({ length: 30 }, (_, i) => ({
    ...item(i + 1, i || null), rect: i === 29 ? rect : outside,
  })));
  const path = regionContext(deep, rect, "frame");
  assert.equal(path.nodes.length, 13);
  assert.equal(path.nodes[0]?.id, 18);
  assert.equal(path.nodes[0]?.parent, null);
  assert(path.truncated && validFrameContext(path));
  const large = snapshot(...Array.from({ length: 40 }, (_, i) => ({
    ...item(i + 1), text: "🪴".repeat(200), textRect: rect,
  })));
  assert(validSnapshot(large));
  const capped = regionContext(large, rect, "frame");
  assert(capped.truncated && capped.hits.length < 40 && capped.hits[0] === 40);
  assert(Buffer.byteLength(JSON.stringify(capped)) <= 16384);
  assert(validFrameContext(capped));
  const full = regionContext(snapshot(...large.nodes.map(({ text, textRect, ...n }) => n)), rect, "frame");
  for (const row of full.nodes) row.text = "🪴".repeat(200);
  assert.equal(validFrameContext(full), null);
});

test("host snapshot rejects malformed geometry, ancestry, leaked fields and oversized snippets", () => {
  const node = { ...item(1), text: "ok", textRect: rect };
  assert(validSnapshot(snapshot(node, item(2, 1))));
  for (const patch of [
    { id: NaN }, { id: 1.5 }, { id: Number.MAX_SAFE_INTEGER + 1 }, { parent: 1 }, { parent: 2 },
    { rank: Infinity }, { rank: NaN }, { segment: "x".repeat(121) }, { segment: "div.a.b.c.d" },
    { segment: "input" }, { segment: "div#secret" }, { segment: "span#abc123456789" },
    { text: "🌐".repeat(201) }, { text: "https://example.invalid" }, { text: "Bearer abcdefghijklmnop" },
    { textRect: undefined }, { textRect: outside }, { textRect: { ...rect, x: Infinity } },
    { rect: { ...rect, x: -1 } }, { rect: { ...rect, width: 0 } }, { rect: { ...rect, x: 599 } },
    { rect: { ...rect, value: "bad" } }, { value: "bad" },
  ]) assert.equal(validSnapshot(snapshot({ ...node, ...patch })), null, JSON.stringify(patch));
  assert.equal(validSnapshot(snapshot(node, node)), null);
  assert.equal(validSnapshot({ ...snapshot(node), extra: true }), null);
  assert.equal(validSnapshot({ ...snapshot(node), viewport: { ...viewport, extra: true } }), null);
  assert.equal(validSnapshot(snapshot(...Array.from({ length: 1501 }, (_, i) => item(i)))), null);
});

test("host event correlates source and viewport before handoff", () => {
  const armed = { id: "one", target: 10, source: "secondary" as const };
  const frame = { ...armed, viewport, png_base64: "iVBORw0KGgo=", snapshot: snapshot(item(1)) };
  assert.deepEqual(validFrozen(frame, armed), frame);
  for (const patch of [{ source: "main" }, { id: "two" }, { target: 11 }]) {
    assert.equal(validFrozen({ ...frame, ...patch }, armed), null);
  }
  for (const patch of [{ viewport: { ...viewport, width: 601 } }, { nodes: [item(1, 1)] }]) {
    const accepted = validFrozen({ ...frame, snapshot: { ...frame.snapshot, ...patch } }, armed);
    assert(accepted && accepted.snapshot === null);
    assert(regionContext(accepted.snapshot, rect, accepted.source).partial);
  }
});

test("frame context rejects unknown fields, broken links and unreferenced data", () => {
  const context = regionContext(snapshot(item(1), item(2, 1)), rect, "frame");
  const [a, b] = context.nodes;
  for (const patch of [
    { source: "main" }, { v: 2 }, { partial: 1 }, { hits: [2, 2] }, { hits: [3] },
    { nodes: [a, { ...b, href: "bad" }] }, { nodes: [{ ...a, children: [] }, b] },
    { nodes: [{ ...a, children: [2, 3] }, b] }, { nodes: [a, { ...b, parent: null }] },
    { nodes: [a, { ...b, id: 1 }] }, { nodes: [a, { ...b, text: "sk-0123456789abcdef" }] },
    { hits: [2], nodes: [{ ...a, text: "outside" }, b] }, { hits: [1] },
  ]) assert.equal(validFrameContext({ ...context, ...patch }), null, JSON.stringify(patch));
  const reply = parseLineageResponse({ wsPreviewLineage: {
    id: 1, ok: true, target: "p", chain: ["span#api-key", "div"], text: "Bearer 123456789",
  } });
  assert.deepEqual(reply?.lineage, { target: "p", chain: ["div"], text: "" });
});

test("expired budget stops before the first DOM probe", async () => {
  const doc = { defaultView: { innerWidth: 100, innerHeight: 80 }, documentElement: {} } as Document;
  const result = await collectFrozenDOM(doc, { deadline: performance.now() - 1, maxNodes: 1500 });
  assert(result && result.partial && result.truncated && !result.nodes.length);
});
