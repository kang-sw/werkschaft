import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import {
  buildCodeBody,
  encodedPayloadRanges,
  getTabCopyPayload,
  type EncodedRange,
} from "./ephemeral-audit-popup.ts";
import type { EphemeralBody, EphemeralCallDetail } from "./ephemeral-audit-logic.ts";

const vectors = (
  JSON.parse(
    readFileSync(new URL("../../../internal/wsdashboard/testdata/audit-encoded-payload-vectors.json", import.meta.url), "utf8"),
  ) as { cases: Array<{ name: string; input: string; ranges: EncodedRange[] }> }
).cases;
const run = vectors.find((c) => c.name === "bare run of 1024 chars")?.input ?? "";

// Just the DOM surface buildCodeBody touches.
class Node_ {
  children: Node_[] = [];
  parentNode: Node_ | null = null;
  attrs = new Map<string, string>();
  listeners = new Map<string, (e: { target: Node_ }) => void>();
  className = "";
  type = "";
  hidden = false;
  private text = "";
  get textContent(): string {
    return this.text + this.children.map((c) => c.textContent).join("");
  }
  set textContent(v: string) {
    this.children = [];
    this.text = v;
  }
  appendChild(c: Node_): Node_ {
    c.parentNode = this;
    this.children.push(c);
    return c;
  }
  append(...kids: Node_[]): void {
    for (const k of kids) this.appendChild(k);
  }
  get nextSibling(): Node_ | null {
    const kids = this.parentNode?.children ?? [];
    return kids[kids.indexOf(this) + 1] ?? null;
  }
  setAttribute(k: string, v: string): void {
    this.attrs.set(k, v);
  }
  getAttribute(k: string): string | null {
    return this.attrs.get(k) ?? null;
  }
  addEventListener(type: string, fn: (e: { target: Node_ }) => void): void {
    this.listeners.set(type, fn);
  }
  closest(): Node_ | null {
    return this.attrs.has("data-au-b64-toggle") ? this : null;
  }
  byClass(name: string): Node_[] {
    const own: Node_[] = this.className.split(" ").includes(name) ? [this] : [];
    return [...own, ...this.children.flatMap((c) => c.byClass(name))];
  }
}

const doc = {
  createElement: () => new Node_(),
  createTextNode: (text: string) => {
    const n = new Node_();
    n.textContent = text;
    return n;
  },
} as unknown as Document;

const t = (key: string, ...args: Array<string | number>): string => [key, ...args].join(":");

function render(text: string, redactions: number): Node_ {
  const body = { text, redactions, truncated: false } as EphemeralBody;
  return buildCodeBody(doc, t, body, false, true) as unknown as Node_;
}

test("encoded ranges match the shared vectors", () => {
  assert.ok(vectors.length >= 25);
  for (const c of vectors) assert.deepEqual(encodedPayloadRanges(c.input), c.ranges, c.name);
});

test("code body keeps redaction chips and collapses runs beside them", () => {
  const code = render(`a *** ${run} [REDACTED:key]\nplain`, 2);
  assert.deepEqual(code.byClass("au-b64-chip").map((n) => n.textContent), ["base64 · 1.0 KB · show"]);
  assert.deepEqual(
    code.byClass("au-red").filter((n) => !n.className.includes("au-b64-chip")).map((n) => n.textContent),
    ["***", "[REDACTED:key]"],
  );
  const raw = code.byClass("au-b64-raw")[0];
  assert.equal(raw?.hidden, true);
  assert.equal(raw?.textContent, run);
  assert.equal(code.byClass("au-ltxt")[1]?.textContent, "plain");
});

test("one delegated listener toggles the chip and Copy stays unmutated", () => {
  const text = `data:image/png;base64,${run}`;
  const code = render(text, 0);
  const btn = code.byClass("au-b64-chip")[0]!;
  const raw = code.byClass("au-b64-raw")[0]!;
  const click = code.listeners.get("click")!;
  click({ target: btn });
  assert.equal(raw.hidden, false);
  assert.equal(btn.getAttribute("aria-expanded"), "true");
  assert.equal(btn.textContent, "base64 · 1.0 KB · hide");
  assert.equal(btn.parentNode?.getAttribute("data-au-b64"), "expanded");
  click({ target: btn });
  assert.equal(raw.hidden, true);
  assert.equal(btn.textContent, "base64 · 1.0 KB · show");
  click({ target: raw });
  assert.equal(raw.hidden, true);

  const detail = { prompt: { text, redactions: 0, truncated: false } } as unknown as EphemeralCallDetail;
  assert.equal(getTabCopyPayload(detail, "prompt"), text);
});

test("large and malformed data-URL headers stay lossless with exact ranges", () => {
  const payload = "QUJDREVG".repeat(262144); // 2 MiB, single case: no bare run
  const mixed = "aB3d".repeat(524288);
  const short = "QUJD".repeat(64);
  const long = `data:image/png;${"k=v;".repeat(80)}base64,`;
  const cases: Array<[string, string, Array<[number, number, EncodedRange["kind"]]>]> = [
    ["valid header", `data:image/png;base64,${payload}`, [[22, payload.length, "data"]]],
    ["missing comma", `data:image/png;base64 ${short}`, []],
    ["missing ;base64", `data:image/png,${short}`, []],
    ["bad MIME", `data:imagepng;base64,${short}`, []],
    ["header over 256 chars", long + short, []],
    ["dense data: prefixes", "data:".repeat(400000), []],
    ["bare run after malformed header", `data:image/png;base64 ${mixed}`, [[22, mixed.length, "bare"]]],
  ];
  for (const [name, input, want] of cases) {
    const ranges = encodedPayloadRanges(input);
    assert.deepEqual(ranges, want.map(([start, len, kind]) => ({ start, end: start + len, kind })), name);
    let at = 0;
    let joined = "";
    for (const r of ranges) {
      joined += input.slice(at, r.start) + input.slice(r.start, r.end);
      at = r.end;
    }
    assert.ok(joined + input.slice(at) === input, name);
  }
});
