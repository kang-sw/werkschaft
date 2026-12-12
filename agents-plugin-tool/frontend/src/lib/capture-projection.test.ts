import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import {
  CAPTURE_DOM_BUDGET, escapeCaptureText, escapeCaptureAttr, serializeCaptureDOM, fitCaptureProjection,
  validCaptureProjection, projectCaptureContext, legacyLineageProjection, captureLineageState,
} from "./capture-projection.ts";
import type { CaptureProjection } from "./capture-projection.ts";
import type { CaptureContext } from "./window-capture-contract.ts";

type Outcome = Parameters<typeof captureLineageState>[1];
type Legacy = Parameters<typeof legacyLineageProjection>[0];
const fixture = JSON.parse(readFileSync(new URL("../../../internal/wsinbox/testdata/capture-envelope.json", import.meta.url), "utf8")) as {
  valid: { name: string; text: string; capture: { dom: Omit<CaptureProjection, "v"> | null } }[];
  escape: { name: string; raw: string; text: string; attr: string }[];
  projections: { name: string; context: CaptureContext; outcome: Outcome; projection: CaptureProjection | null; lineageState: string }[];
  legacy: { name: string; lineage: Legacy; projection: CaptureProjection | null }[];
  fits: { name: string; input: CaptureProjection; output: CaptureProjection }[];
};
const base = (): CaptureProjection => ({ v: 1, method: "intersect", context: [], ancestorsTruncated: false,
  center: null, items: [{ selector: "button", text: "Hello" }], itemsTruncated: false, budgetTruncated: false });
const byteLength = (p: CaptureProjection): number => Buffer.byteLength(serializeCaptureDOM(p));
for (const row of fixture.valid) test("shared DOM serialization: " + row.name, () => {
  if (row.capture.dom === null) { assert(!row.text.includes("<ws:dom")); return; }
  const p = { v: 1 as const, ...row.capture.dom };
  const start = row.text.indexOf("<ws:dom"), end = row.text.indexOf("</ws:dom>") + "</ws:dom>".length;
  assert.equal(serializeCaptureDOM(p), row.text.slice(start, end));
  assert.deepEqual(validCaptureProjection(p), p);
});
for (const row of fixture.escape) test("shared escape: " + row.name, () => {
  assert.equal(escapeCaptureText(row.raw), row.text);
  assert.equal(escapeCaptureAttr(row.raw), row.attr);
});
for (const row of fixture.projections) test("shared projection: " + row.name, () => {
  const before = structuredClone(row.context);
  const p = projectCaptureContext(row.context);
  assert.deepEqual(p, row.projection);
  assert.equal(captureLineageState(p, row.outcome), row.lineageState);
  assert.deepEqual(row.context, before);
  if (p) { assert(byteLength(p) <= CAPTURE_DOM_BUDGET); assert.deepEqual(validCaptureProjection(p), p); }
});
for (const row of fixture.legacy) test("shared legacy: " + row.name, () => {
  assert.deepEqual(legacyLineageProjection(row.lineage), row.projection);
});
for (const row of fixture.fits) test("shared budget fit: " + row.name, () => {
  const before = structuredClone(row.input);
  const p = fitCaptureProjection(row.input);
  assert.deepEqual(p, row.output);
  assert.deepEqual(validCaptureProjection(row.input), p);
  assert.deepEqual(fitCaptureProjection(p), p);
  assert.deepEqual(row.input, before);
  assert(byteLength(p) <= CAPTURE_DOM_BUDGET);
});

test("normalization, identity and container refinement have independent expected properties", () => {
  const get = (name: string): CaptureProjection => fixture.projections.find(p => p.name === name)!.projection!;
  assert.deepEqual(get("semantic-normalization-and-dedupe").items, [
    { selector: "button#save", text: "Save now" }, { selector: "div.product-card", text: "Card" },
  ]);
  assert.deepEqual(get("drop-container-candidates").items.map(i => i.selector), ["a", "section > button"]);
  assert.deepEqual(get("centre-first-and-items-truncated").items.map(i => i.selector),
    ["button#b4", "button#b0", "button#b1", "button#b2", "button#b3"]);
  assert(get("centre-first-and-items-truncated").itemsTruncated);
  const gap = get("centre-in-gap-and-surrounding-items");
  assert.equal(gap.center, "main#gap");
  assert.deepEqual(gap.context, ["html"]);
  assert.deepEqual(gap.items.map(i => i.selector), ["button#one", "a#two"]);
  assert.match(serializeCaptureDOM(gap), /<ws:center selector="main#gap"\/>\n<ws:item/);
  assert.deepEqual(get("deep-dom-nearest-six-ancestors").context,
    ["div#level3", "div#level4", "div#level5", "div#level6", "div#level7", "div#level8"]);
  assert(get("deep-dom-nearest-six-ancestors").ancestorsTruncated);
  assert.equal(get("dot-in-id-opaque-segment").items[0]!.selector, "button#v1.2.3.4.5.6");
  assert.equal(get("identity-is-id-not-label").items.length, 2);
  const hostile = get("hostile-context-trim-keeps-centre-and-items");
  assert(hostile.budgetTruncated && hostile.context.length < 6);
  assert.equal(hostile.center, "main#gap");
  assert.equal(hostile.items.length, 2);
  assert.equal(captureLineageState(hostile, { timedOut: true }), "ok");
});

test("budget trims excerpts in reverse order, then roots, then trailing items without losing centre", () => {
  const get = (name: string) => fixture.fits.find(p => p.name === name)!;
  const excerpts = get("excerpts-last-to-first");
  assert.equal(excerpts.output.items[0]!.text, excerpts.input.items[0]!.text);
  assert(excerpts.output.items[4]!.text.length < 80);
  assert.deepEqual(excerpts.output.context, ["html"]);
  const pairs = get("excerpt-surrogate-pairs");
  assert(pairs.output.budgetTruncated);
  assert.equal(pairs.output.items[0]!.text, pairs.input.items[0]!.text);
  for (const item of pairs.output.items) assert.equal([...item.text].some(c => /^[\ud800-\udfff]$/.test(c)), false);
  const roots = get("root-context-before-last-item").output;
  assert.equal(roots.items.length, 1);
  assert.equal(roots.items[0]!.text, "");
  assert(roots.context.length > 0 && roots.context.length < 6 && roots.ancestorsTruncated);
  const items = get("drop-items-after-all-context-centre-retained");
  assert.deepEqual(items.output.context, []);
  assert.equal(items.output.ancestorsTruncated, false);
  assert.equal(items.output.center, items.input.center);
  assert.deepEqual(items.output.items, [{ ...items.input.items[0]!, text: "" }]);
  assert(items.output.itemsTruncated && items.output.budgetTruncated);
  const centre = get("centre-only-retained");
  assert.equal(centre.output.center, centre.input.center);
  assert.deepEqual(centre.output.items, []);
});

test("stored projections reject malformed keys, caps, strings and unrepresentable flags", () => {
  const sparse = Array<string>(1);
  for (const patch of [
    { v: 2 }, { method: "grid" }, { extra: true }, { context: ["a b"] }, { context: [""] },
    { context: sparse }, { context: Array(7).fill("a") }, { context: ["a".repeat(121)] },
    { context: ["a\u0085b"] }, { context: ["\ud800"] }, { context: ["a\u2028b"] },
    { center: "a  > b" }, { center: "a > " }, { center: "a".repeat(121) }, { center: "\udc00" },
    { ancestorsTruncated: true }, { ancestorsTruncated: 1 }, { itemsTruncated: "false" }, { budgetTruncated: null },
    { items: [] }, { items: Array(6).fill({ selector: "a", text: "" }) },
    { items: [{ selector: "a", text: "x".repeat(81) }] }, { items: [{ selector: "a", text: "\n" }] },
    { items: [{ selector: "a", text: "\r" }] }, { items: [{ selector: "a", text: "\u007f" }] },
    { items: [{ selector: "a", text: "\ud800" }] }, { items: [{ selector: "a", text: "\u2029" }] },
    { items: [{ selector: "a", text: "", extra: true }] }, { items: [{ selector: "a" }] },
  ]) assert.equal(validCaptureProjection({ ...base(), ...patch }), null, JSON.stringify(patch));
  const missing: Partial<CaptureProjection> = base(); delete missing.center;
  assert.equal(validCaptureProjection(missing), null);
  assert.equal(validCaptureProjection(Object.assign(Object.create({ extra: true }), base())), null);
  assert.equal(validCaptureProjection({ ...base(), [Symbol("extra")]: true }), null);
  for (const value of [undefined, null, [], 1, "projection"]) assert.equal(validCaptureProjection(value), null);
  assert(validCaptureProjection({ ...base(), center: "button", items: [] }));
  assert(validCaptureProjection({ ...base(), context: ["\ufeff"] }));
  const p = base(), copy = validCaptureProjection(p)!;
  copy.items[0]!.text = "Changed"; copy.context.push("html");
  assert.equal(p.items[0]!.text, "Hello"); assert.deepEqual(p.context, []);
});

test("selectors keep whole dot-bearing segments when dropping long root-side paths", () => {
  const nodes: CaptureContext["nodes"] = [
    { id: 1, parent: null, segment: "main", children: [2, 5] },
    { id: 2, parent: 1, segment: "div#" + "x".repeat(90), children: [3] },
    { id: 3, parent: 2, segment: "section#" + "y".repeat(60), children: [4] },
    { id: 4, parent: 3, segment: "span#v1.2.3.4.5", text: "x".repeat(79) + "😀tail", children: [] },
    { id: 5, parent: 1, segment: "aside", children: [] },
  ];
  const p = projectCaptureContext({ v: 1, source: "frame", hits: [4, 5], nodes, partial: false, truncated: false })!;
  assert.equal(p.items[0]!.selector, nodes[2]!.segment + " > " + nodes[3]!.segment);
  assert.equal(p.items[0]!.text, "x".repeat(79));
  assert.deepEqual(p.context, ["main"]);
});

test("closed-set escaping protects image markers in raw attributes even though stored selectors forbid spaces", () => {
  const p = { ...base(), center: '[Image #12]"<&', items: [{ selector: "[Image #9]", text: "[Image #3] &amp;" }] };
  assert.equal(validCaptureProjection(p), null);
  assert.match(serializeCaptureDOM(p), /selector="&#91;Image #12]&quot;&lt;&amp;"/);
  assert.match(serializeCaptureDOM(p), /selector="&#91;Image #9]">&#91;Image #3] &amp;amp;/);
  assert.equal(escapeCaptureAttr("'\u2028&#x2028;"), "'\u2028&amp;#x2028;");
});
